import { useEffect, useState } from 'react'
import { Alert, Badge, Button, Modal, Select } from '../../../../shared/components'
import type { ProxyGroupConnectorApplyResult, ProxyGroupConnectorState } from '../../types'

interface ProxyGroupKernelModalProps {
  open: boolean
  loading: boolean
  result: ProxyGroupConnectorApplyResult | null
  saving: boolean
  states: ProxyGroupConnectorState[]
  verifying: boolean
  onClose: () => void
  onSave: (overrides: Record<string, string>) => void
  onVerifyDeep: () => void
}

const FOLLOW_GLOBAL = ''

const CONNECTOR_OPTIONS = [
  { value: FOLLOW_GLOBAL, label: '跟随全局' },
  { value: 'xray', label: 'xray 组合栈' },
  { value: 'mihomo', label: 'mihomo 独立栈' },
]

/** 按分组指定连接栈（内核）。保存后由后端落盘、回读并逐节点验证。 */
export function ProxyGroupKernelModal({
  open,
  loading,
  result,
  saving,
  states,
  verifying,
  onClose,
  onSave,
  onVerifyDeep,
}: ProxyGroupKernelModalProps) {
  const [draft, setDraft] = useState<Record<string, string>>({})

  useEffect(() => {
    if (!open) return
    const next: Record<string, string> = {}
    for (const state of states) {
      next[state.groupName] = state.overrideConnector || FOLLOW_GLOBAL
    }
    setDraft(next)
  }, [open, states])

  const busy = saving || verifying
  const dirty = states.some(state => (draft[state.groupName] || FOLLOW_GLOBAL) !== (state.overrideConnector || FOLLOW_GLOBAL))

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="分组内核"
      width="820px"
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            关闭
          </Button>
          <Button variant="secondary" onClick={onVerifyDeep} loading={verifying} disabled={busy}>
            深验证（真实起内核）
          </Button>
          <Button onClick={() => onSave(draft)} loading={saving} disabled={busy || !dirty}>
            保存并验证
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-xs leading-5 text-[var(--color-text-muted)]">
          分组连接栈决定该组节点用哪套内核。ss + obfs、wireguard 等只有 mihomo 能跑；hysteria2 / tuic 在 xray 组合栈里由 sing-box 承接。
          未指定的分组跟随全局设置。保存后后端会落盘、回读校验，并按新栈逐个解析节点。
        </p>

        {loading ? (
          <div className="py-6 text-center text-sm text-[var(--color-text-muted)]">正在读取分组…</div>
        ) : states.length === 0 ? (
          <div className="py-6 text-center text-sm text-[var(--color-text-muted)]">还没有代理分组</div>
        ) : (
          <div className="overflow-hidden rounded-lg border border-[var(--color-border-default)]">
            <div className="grid grid-cols-[minmax(0,1fr)_88px_120px_190px] gap-3 bg-[var(--color-bg-secondary)] px-3 py-2 text-xs text-[var(--color-text-muted)]">
              <span>分组</span>
              <span className="text-right">节点数</span>
              <span>当前可用</span>
              <span>连接栈</span>
            </div>
            <div className="divide-y divide-[var(--color-border-default)]">
              {states.map(state => {
                const value = draft[state.groupName] ?? FOLLOW_GLOBAL
                const effective = value || state.effectiveConnector
                return (
                  <div
                    key={state.groupName}
                    className="grid grid-cols-[minmax(0,1fr)_88px_120px_190px] items-center gap-3 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <div className="truncate text-sm text-[var(--color-text-primary)]" title={state.groupName}>
                        {state.groupName}
                      </div>
                      <div className="text-xs text-[var(--color-text-muted)]">
                        {state.inherited && value === FOLLOW_GLOBAL ? '跟随全局' : `生效：${effective}`}
                      </div>
                    </div>
                    <div className="text-right text-sm text-[var(--color-text-secondary)]">{state.proxyCount}</div>
                    <div className="text-xs">
                      {state.incompatibleCount > 0 ? (
                        <Badge variant="warning">
                          {state.compatibleCount} 可用 / {state.incompatibleCount} 不兼容
                        </Badge>
                      ) : (
                        <Badge variant="success">{state.compatibleCount} 可用</Badge>
                      )}
                    </div>
                    <Select
                      className="w-full"
                      options={CONNECTOR_OPTIONS}
                      value={value}
                      disabled={busy}
                      onChange={event =>
                        setDraft(current => ({ ...current, [state.groupName]: event.target.value }))
                      }
                    />
                  </div>
                )
              })}
            </div>
          </div>
        )}

        {result && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Badge variant={result.persistVerified ? 'success' : 'error'}>
                {result.persistVerified ? '配置已落盘并回读一致' : '配置回读未通过'}
              </Badge>
              <Badge variant={result.allGroupsApplied ? 'success' : 'warning'}>
                {result.allGroupsApplied ? '全部节点可解析' : '仍有节点无法解析'}
              </Badge>
              {result.deepVerified && <Badge variant="info">已真实验证内核启动</Badge>}
              {result.clearedKernels > 0 && (
                <Badge variant="info">清理冲突的节点内核指定 {result.clearedKernels} 个</Badge>
              )}
            </div>

            {result.groups.map(group => (
              <div
                key={group.groupName}
                className="rounded-lg border border-[var(--color-border-default)] bg-[var(--color-bg-secondary)] px-3 py-2 text-xs"
              >
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[var(--color-text-primary)]">{group.groupName}</span>
                  <Badge variant="default">{group.connector}</Badge>
                  <span className="text-[var(--color-text-muted)]">
                    {group.compatibleCount}/{group.proxyCount} 可解析
                  </span>
                  {Object.entries(group.engineCounts).map(([engine, count]) => (
                    <span key={engine} className="text-[var(--color-text-muted)]">
                      {engine} × {count}
                    </span>
                  ))}
                  {group.deepChecked > 0 && (
                    <span className="text-[var(--color-text-muted)]">
                      深验证 {group.deepChecked} 个
                    </span>
                  )}
                </div>
                {[...group.failures, ...group.deepFailures].map((failure, index) => (
                  <div key={`${group.groupName}-${index}`} className="mt-1 text-[var(--color-error)]">
                    {failure}
                  </div>
                ))}
              </div>
            ))}

            {result.warnings.length > 0 && (
              <Alert type="warning" message={<span className="whitespace-pre-line">{result.warnings.join('\n')}</span>} />
            )}
          </div>
        )}
      </div>
    </Modal>
  )
}
