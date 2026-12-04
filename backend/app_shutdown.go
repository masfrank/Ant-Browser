package backend

import (
	"ant-chrome/backend/internal/logger"
	"context"
	"os/exec"
	goruntime "runtime"
	"strings"
	"sync"
	"time"
)

// shutdownCDPCloseBudget 是所有实例优雅关闭共用的总等待上限。
const shutdownCDPCloseBudget = 6 * time.Second

func (a *App) shutdown(ctx context.Context) {
	log := logger.New("App")
	a.stopRuntimeEvents()
	a.stopBackupScheduler()
	a.stopProxySourceRefreshScheduler()
	if a.shouldStopRuntimeServicesOnShutdown() {
		log.Info("应用正在关闭...")
		a.stopRuntimeServices()
	} else {
		log.Info("应用正在关闭（保留当前已打开的浏览器实例）...")
		a.stopAppOnlyRuntimeServices()
	}
	a.finalizeShutdown()
}

func (a *App) GetInterceptor() *logger.MethodInterceptor {
	return a.interceptor
}

// ForceQuit 设置强制退出标志并调用 runtime.Quit
func (a *App) ForceQuit() {
	a.setQuitMode(quitModeFull)
	a.stopRuntimeEvents()
	a.stopRuntimeServices()
	a.runtimeQuit()
}

// QuitAppOnly 仅退出应用本身，保留当前已打开的浏览器实例。
func (a *App) QuitAppOnly() {
	a.setQuitMode(quitModeAppOnly)
	a.stopRuntimeEvents()
	a.runtimeQuit()
}

func Start(a *App, ctx context.Context) {
	a.startup(ctx)
}

func Stop(a *App, ctx context.Context) {
	a.shutdown(ctx)
}

func platformSupportsTrayCloseFlow() bool {
	return platformSupportsTrayCloseFlowForOS(goruntime.GOOS)
}

func platformSupportsTrayCloseFlowForOS(goos string) bool {
	return strings.EqualFold(strings.TrimSpace(goos), "windows")
}

func (a *App) setQuitMode(mode quitMode) {
	a.quitMu.Lock()
	defer a.quitMu.Unlock()
	a.forceQuit = true
	a.quitMode = mode
}

func (a *App) isQuitRequested() bool {
	a.quitMu.RLock()
	defer a.quitMu.RUnlock()
	return a.forceQuit
}

func (a *App) shouldStopRuntimeServicesOnShutdown() bool {
	a.quitMu.RLock()
	defer a.quitMu.RUnlock()
	return a.quitMode != quitModeAppOnly
}

func ShouldBlockClose(a *App, ctx context.Context) bool {
	if a.isQuitRequested() {
		return false
	}
	if !platformSupportsTrayCloseFlow() {
		return false
	}
	a.emitRuntimeEventWithContext(ctx, "app:request-close")
	return true
}

func (a *App) stopRuntimeServices() {
	a.stopRuntimeEvents()
	a.waitBackgroundTasks()
	a.stopServicesOnce.Do(func() {
		if a.automationMgr != nil {
			a.automationMgr.StopAllTasks()
		}
		if a.speedScheduler != nil {
			a.speedScheduler.Stop()
			a.speedScheduler = nil
		}
		a.stopTrackedBrowserProcesses()
		if a.xrayMgr != nil {
			a.xrayMgr.StopAll()
		}
		a.clearProfileProxyBridges()
		if a.clashMgr != nil {
			a.clashMgr.StopAll()
		}
		if a.singboxMgr != nil {
			a.singboxMgr.StopAll()
		}
	})
}

func (a *App) stopAppOnlyRuntimeServices() {
	a.stopRuntimeEvents()
	a.waitBackgroundTasks()
	if a.automationMgr != nil {
		a.automationMgr.StopAllTasks()
	}
	if a.speedScheduler != nil {
		a.speedScheduler.Stop()
		a.speedScheduler = nil
	}
}

func (a *App) stopTrackedBrowserProcesses() {
	if a.browserMgr == nil {
		return
	}

	// 先尝试 CDP 优雅关闭：Chromium 收到 Browser.close 后会自己落盘会话数据，
	// 标签页恢复靠的就是这些文件；直接杀进程会让会话数据停在未写入状态。
	type shutdownTarget struct {
		cmd       *exec.Cmd
		debugPort int
	}

	a.browserMgr.Mutex.Lock()
	targets := make([]shutdownTarget, 0, len(a.browserMgr.BrowserProcesses))
	seen := make(map[string]struct{}, len(a.browserMgr.BrowserProcesses))
	for profileID, cmd := range a.browserMgr.BrowserProcesses {
		debugPort := 0
		if profile := a.browserMgr.Profiles[profileID]; profile != nil {
			debugPort = profile.DebugPort
		}
		targets = append(targets, shutdownTarget{cmd: cmd, debugPort: debugPort})
		seen[profileID] = struct{}{}
	}
	for profileID, profile := range a.browserMgr.Profiles {
		if profile == nil || !profile.Running {
			continue
		}
		if _, ok := seen[profileID]; ok {
			continue
		}
		targets = append(targets, shutdownTarget{debugPort: profile.DebugPort})
	}
	a.browserMgr.Mutex.Unlock()

	// 并发关闭并共享一个总预算：串行等待会把退出时间乘以实例数，
	// 20 个实例各卡 5 秒就是 100 秒。超预算的直接回退到强杀。
	closed := make([]bool, len(targets))
	deadline := time.Now().Add(shutdownCDPCloseBudget)
	var wg sync.WaitGroup
	for index, target := range targets {
		if target.debugPort <= 0 {
			continue
		}
		wg.Add(1)
		go func(index int, port int) {
			defer wg.Done()
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return
			}
			closed[index] = tryCloseBrowserViaCDP(port, remaining)
		}(index, target.debugPort)
	}
	wg.Wait()

	for index, target := range targets {
		if closed[index] {
			continue
		}
		if target.cmd != nil {
			_ = a.stopProcessCmd(target.cmd)
		}
	}

	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	for profileID, profile := range a.browserMgr.Profiles {
		if profile == nil {
			continue
		}
		if profile.Running || a.browserMgr.BrowserProcesses[profileID] != nil {
			a.markProfileStoppedLocked(profileID, profile)
		}
	}
	a.browserMgr.BrowserProcesses = make(map[string]*exec.Cmd)
}

func (a *App) finalizeShutdown() {
	a.finalizeOnce.Do(func() {
		if a.launchServer != nil {
			_ = a.launchServer.Stop()
		}
		if a.db != nil {
			_ = a.db.Close()
		}
		_ = logger.Close()
	})
}
