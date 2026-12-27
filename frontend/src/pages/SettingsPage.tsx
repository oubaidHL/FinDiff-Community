// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus, Trash2, Send, Loader2, Save, Globe, Check, Download, ShieldCheck } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import { settingsApi, type AlertRule, type WebhookChannel, type RetentionSettings, type AISettings, type PruneResult } from '@/api/settings'
import { twoFactorApi, usersApi, type AppUser, type Role } from '@/api/auth'
import QRCode from 'qrcode'
import { useAuth } from '@/hooks/useAuth'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import AISummarySection from '@/components/AISummarySection'
import RetentionArchives from '@/components/RetentionArchives'
import ScheduledReports from '@/components/ScheduledReports'
import SSOSection from '@/components/SSOSection'
import { hasRole } from '@/lib/roles'
import { ApiError } from '@/api/client'
import { LANGUAGES } from '@/i18n'
import { cn } from '@/lib/utils'
import ChangePasswordForm from '@/components/auth/ChangePasswordForm'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import ListInput from '@/components/ui/ListInput'
import { copyText } from '@/lib/clipboard'
import { newId } from '@/lib/id'

const inputClass = 'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'
const sectionClass = 'rounded-md border border-border bg-card p-5'

export default function SettingsPage() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const isAdmin = hasRole(user, 'admin')
  // One long page; the links on top save an administrator the scrolling.
  const groups = [
    { id: 'account', content: <><LanguageSection /><AccountSection /><TwoFactorSection /></> },
    ...(isAdmin
      ? [
          { id: 'users', content: <UsersSection /> },
          { id: 'sso', content: <SSOSection /> },
          { id: 'alerts', content: <><WebhooksSection /><AlertRulesSection /></> },
          { id: 'data', content: <><RetentionSection /><BackupSection /></> },
          { id: 'ai', content: <><AISection /><AISummarySection /></> },
          { id: 'reports', content: <ScheduledReports /> },
        ]
      : []),
  ]
  return (
    <div>
      <PageHeader title={t('settings.title')} description={isAdmin ? t('settings.description') : t('settings.descriptionUser')} />
      {isAdmin && (
        <nav aria-label={t('settings.onThisPage')} className="sticky top-12 z-20 flex gap-1 overflow-x-auto border-b border-border bg-background px-4 py-2 md:top-0 md:px-8">
          {groups.map((g) => (
            <a key={g.id} href={`#${g.id}`} className="shrink-0 rounded-md px-2.5 py-1.5 text-sm text-muted-foreground hover:bg-muted hover:text-foreground">
              {t(`settings.nav.${g.id}`)}
            </a>
          ))}
        </nav>
      )}
      <div className="space-y-6 px-4 py-4 md:px-8 md:py-6">
        {groups.map((g) => (
          <div key={g.id} id={g.id} className="scroll-mt-28 space-y-6 md:scroll-mt-16">
            {g.content}
          </div>
        ))}
      </div>
    </div>
  )
}

function SaveError({ message }: { message: string | null }) {
  return message ? <p role="alert" className="mt-3 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{message}</p> : null
}

function SavedNote() {
  const { t } = useTranslation()
  return (
    <span role="status" className="flex items-center gap-1 text-xs text-diff-insert">
      <Check size={12} aria-hidden="true" /> {t('settings.saved')}
    </span>
  )
}

const reason = (err: unknown, fallback: string) => (err instanceof ApiError ? err.message : fallback)

function LanguageSection() {
  const { t, i18n } = useTranslation()
  return (
    <section className={sectionClass}>
      <h2 className="mb-1 flex items-center gap-1.5 text-sm font-semibold text-foreground">
        <Globe size={14} /> {t('settings.language')}
      </h2>
      <p className="mb-4 text-xs text-muted-foreground">{t('settings.languageDesc')}</p>
      <select aria-label={t('settings.language')} value={i18n.language} onChange={(e) => i18n.changeLanguage(e.target.value)} className={cn(inputClass, 'max-w-xs')}>
        {LANGUAGES.map((l) => (
          <option key={l.code} value={l.code}>
            {l.label}
          </option>
        ))}
      </select>
    </section>
  )
}

function AccountSection() {
  const { t } = useTranslation()
  const [saved, setSaved] = useState(false)

  return (
    <section className={sectionClass}>
      <h2 className="mb-1 text-sm font-semibold text-foreground">{t('settings.changePassword')}</h2>
      <p className="mb-4 text-xs text-muted-foreground">{t('changePassword.voluntaryHint')}</p>
      <div className="max-w-sm">
        <ChangePasswordForm onSuccess={() => setSaved(true)} />
      </div>
      {saved && (
        <p className="mt-3 flex items-center gap-1.5 text-xs text-diff-insert">
          <Check size={12} /> {t('changePassword.success')}
        </p>
      )}
    </section>
  )
}

function UsersSection() {
  const { t } = useTranslation()
  const { user: me } = useAuth()
  const [users, setUsers] = useState<AppUser[]>([])
  const [loading, setLoading] = useState(true)
  const [showAdd, setShowAdd] = useState(false)
  const [newUsername, setNewUsername] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [newRole, setNewRole] = useState<Role>('viewer')
  const [createError, setCreateError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<AppUser | null>(null)
  const [deleteError, setDeleteError] = useState<string | null>(null)
  const [resetTarget, setResetTarget] = useState<AppUser | null>(null)

  function load() {
    usersApi
      .list()
      .then(setUsers)
      .catch(() => setDeleteError(t('common.loadFailed')))
      .finally(() => setLoading(false))
  }

  useEffect(load, [])

  async function handleCreate() {
    setCreateError(null)
    setCreating(true)
    try {
      await usersApi.create(newUsername, newPassword, newRole)
      setShowAdd(false)
      setNewUsername('')
      setNewPassword('')
      setNewRole('viewer')
      load()
    } catch (err) {
      setCreateError(err instanceof ApiError ? err.message : t('users.createFailed'))
    } finally {
      setCreating(false)
    }
  }

  async function handleRoleChange(u: AppUser, role: Role) {
    setDeleteError(null)
    try {
      await usersApi.setRole(u.id, role)
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : t('users.roleChangeFailed'))
    }
    load()
  }

  async function handleReset2fa() {
    if (!resetTarget) return
    setDeleteError(null)
    try {
      await usersApi.reset2fa(resetTarget.id)
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : t('twoFactor.resetFailed'))
    }
    setResetTarget(null)
    load()
  }

  async function handleDelete() {
    if (!deleteTarget) return
    setDeleteError(null)
    try {
      await usersApi.remove(deleteTarget.id)
      setDeleteTarget(null)
      load()
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : t('users.deleteFailed'))
      setDeleteTarget(null)
    }
  }

  return (
    <section className={sectionClass}>
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h2 className="text-sm font-semibold text-foreground">{t('users.title')}</h2>
          <p className="text-xs text-muted-foreground">{t('users.description')}</p>
        </div>
        <button
          onClick={() => setShowAdd(true)}
          className="flex shrink-0 whitespace-nowrap items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90"
        >
          <Plus size={14} /> {t('users.addUser')}
        </button>
      </div>

      {deleteError && <p role="alert" className="mb-3 text-xs text-diff-delete">{deleteError}</p>}

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : (
        <ul className="divide-y divide-border rounded-md border border-border">
          {users.map((u) => (
            <li key={u.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-sm">
              <div>
                <span className="font-medium text-foreground">{u.username}</span>
                <span className="ml-2 text-xs text-muted-foreground">
                  {u.must_change_password ? t('users.mustChangePassword') : t('users.active')}
                </span>
                {u.totp_enabled && (
                  <span className="ml-2 inline-flex items-center gap-1 rounded bg-diff-insert-bg px-1.5 py-0.5 text-[11px] font-medium text-diff-insert">
                    <ShieldCheck size={11} /> 2FA
                  </span>
                )}
              </div>
              <div className="flex items-center gap-3">
              {u.totp_enabled && (
                <button
                  onClick={() => setResetTarget(u)}
                  className="text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
                  title={t('twoFactor.resetHint')}
                >
                  {t('twoFactor.reset')}
                </button>
              )}
              <select
                value={u.role}
                onChange={(e) => handleRoleChange(u, e.target.value as Role)}
                disabled={u.username === me?.username}
                aria-label={t('users.role')}
                title={u.username === me?.username ? t('users.cannotChangeOwnRole') : t('users.role')}
                className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground disabled:opacity-50"
              >
                {(['viewer', 'editor', 'admin'] as Role[]).map((r) => (
                  <option key={r} value={r}>
                    {t(`users.role_${r}`)}
                  </option>
                ))}
              </select>
              <button
                onClick={() => setDeleteTarget(u)}
                aria-label={t('users.deleteUserLabel', { username: u.username })}
                disabled={u.username === 'admin' || users.length <= 1}
                title={u.username === 'admin' ? t('users.cannotDeleteAdmin') : users.length <= 1 ? t('users.cannotDeleteLast') : undefined}
                className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete disabled:opacity-30"
              >
                <Trash2 size={14} />
              </button>
              </div>
            </li>
          ))}
        </ul>
      )}

      <Modal open={showAdd} onClose={() => setShowAdd(false)} title={t('users.addUserTitle')}>
        <p className="mb-3 text-xs text-muted-foreground">{t('users.addUserHint')}</p>
        <div className="space-y-3">
          <div>
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('users.username')}</label>
            <input aria-label={t('users.username')} value={newUsername} onChange={(e) => setNewUsername(e.target.value)} className={inputClass} />
          </div>
          <div>
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('users.tempPassword')}</label>
            <input aria-label={t('users.tempPassword')} type="text" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} className={inputClass} />
            <p className="mt-1 text-[11px] text-muted-foreground">{t('users.tempPasswordHint')}</p>
          </div>
          <div>
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('users.role')}</label>
            <select aria-label={t('users.role')} value={newRole} onChange={(e) => setNewRole(e.target.value as Role)} className={inputClass}>
              {(['viewer', 'editor', 'admin'] as Role[]).map((r) => (
                <option key={r} value={r}>
                  {t(`users.role_${r}`)}
                </option>
              ))}
            </select>
            <p className="mt-1 text-[11px] text-muted-foreground">{t(`users.roleHint_${newRole}`)}</p>
          </div>
          {createError && <p role="alert" className="text-xs text-diff-delete">{createError}</p>}
          <button
            onClick={handleCreate}
            disabled={creating || !newUsername || newPassword.length < 8}
            className="w-full rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {creating ? t('common.saving') : t('users.addUser')}
          </button>
        </div>
      </Modal>

      <ConfirmDialog
        open={resetTarget !== null}
        title={t('twoFactor.resetTitle')}
        message={resetTarget ? t('twoFactor.resetConfirm', { username: resetTarget.username }) : ''}
        danger
        confirmLabel={t('twoFactor.reset')}
        onConfirm={handleReset2fa}
        onCancel={() => setResetTarget(null)}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        title={t('users.deleteUserTitle')}
        message={deleteTarget ? t('users.deleteUserConfirm', { username: deleteTarget.username }) : ''}
        danger
        confirmLabel={t('common.delete')}
        onConfirm={handleDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </section>
  )
}

function WebhooksSection() {
  const { t } = useTranslation()
  const [channels, setChannels] = useState<WebhookChannel[]>([])
  const [loading, setLoading] = useState(true)
  // Saving after a failed load would overwrite the stored settings with these defaults.
  const [loadFailed, setLoadFailed] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testStatus, setTestStatus] = useState<Record<string, string>>({})
  const [dirty, setDirty] = useState(false)
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [digestMsg, setDigestMsg] = useState<string | null>(null)

  async function handleFlush() {
    setDigestMsg(null)
    try {
      const r = await settingsApi.flushDigests()
      setDigestMsg(t('settings.digestFlushed', { delivered: r.delivered, pending: r.pending }))
    } catch (err) {
      setDigestMsg(err instanceof ApiError ? err.message : t('settings.digestFailed'))
    }
  }

  function refresh() {
    settingsApi
      .listWebhooks()
      .then((c) => {
        setChannels(c ?? [])
        setDirty(false)
      })
      .catch(() => {
        setLoadFailed(true)
        setError(t('common.loadFailed'))
      })
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  function edit(change: (cs: WebhookChannel[]) => WebhookChannel[]) {
    setChannels(change)
    setDirty(true)
    setSaved(false)
  }

  function addChannel(type: WebhookChannel['type']) {
    edit((cs) => [
      ...cs,
      { id: newId(), type, enabled: true, name: t('settings.newChannel', { type: t(`settings.kind.${type}`) }), smtp_to: [] },
    ])
  }

  function updateChannel(id: string, patch: Partial<WebhookChannel>) {
    edit((cs) => cs.map((c) => (c.id === id ? { ...c, ...patch } : c)))
  }

  function removeChannel(id: string) {
    edit((cs) => cs.filter((c) => c.id !== id))
  }

  async function handleSave() {
    setSaving(true)
    setError(null)
    try {
      await settingsApi.saveWebhooks(channels)
      setSaved(true)
      refresh()
    } catch (err) {
      setError(t('settings.saveFailed', { error: reason(err, t('login.genericError')) }))
    } finally {
      setSaving(false)
    }
  }

  async function handleTest(channel: WebhookChannel) {
    setTestStatus((s) => ({ ...s, [channel.id]: 'sending' }))
    try {
      await settingsApi.testWebhook(channel)
      setTestStatus((s) => ({ ...s, [channel.id]: 'sent' }))
    } catch {
      setTestStatus((s) => ({ ...s, [channel.id]: 'failed' }))
    }
  }

  return (
    <section className={sectionClass}>
      <div className="mb-4 flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
        <div>
          <h2 className="text-sm font-semibold text-foreground">{t('settings.alertChannels')}</h2>
          <p className="text-xs text-muted-foreground">{t('settings.alertChannelsDesc')}</p>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {(['slack', 'teams', 'smtp', 'generic_http', 'pagerduty', 'opsgenie'] as const).map((type) => (
            <button
              key={type}
              onClick={() => addChannel(type)}
              className="flex items-center gap-1 rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted"
            >
              <Plus size={12} aria-hidden="true" /> {t(`settings.kind.${type}`)}
            </button>
          ))}
        </div>
      </div>

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : channels.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('settings.noChannelsYet')}</p>
      ) : (
        <div className="space-y-3">
          {channels.map((ch) => (
            <div key={ch.id} className="rounded-md border border-border p-3">
              <div className="mb-2 flex items-center gap-2">
                <input type="checkbox" aria-label={t('settings.channelEnabled', { name: ch.name })} checked={ch.enabled} onChange={(e) => updateChannel(ch.id, { enabled: e.target.checked })} />
                <input
                  aria-label={t('settings.channelName')}
                  value={ch.name}
                  onChange={(e) => updateChannel(ch.id, { name: e.target.value })}
                  className="min-w-0 flex-1 rounded border border-transparent bg-transparent px-1 text-sm font-medium outline-none focus:border-border focus:bg-background"
                />
                <span className="rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">{t(`settings.kind.${ch.type}`)}</span>
                <button onClick={() => handleTest(ch)} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={`${t('settings.sendTest')}: ${ch.name}`} title={t('settings.sendTest')}>
                  {testStatus[ch.id] === 'sending' ? <Loader2 size={14} className="animate-spin" /> : <Send size={14} />}
                </button>
                <button onClick={() => removeChannel(ch.id)} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" aria-label={`${t('settings.remove')}: ${ch.name}`} title={t('settings.remove')}>
                  <Trash2 size={14} />
                </button>
              </div>
              {testStatus[ch.id] === 'sent' && <p className="mb-2 text-xs text-diff-insert">{t('settings.testSent')}</p>}
              {testStatus[ch.id] === 'failed' && <p className="mb-2 text-xs text-diff-delete">{t('settings.testFailed')}</p>}

              {ch.type === 'smtp' ? (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  <input placeholder={t('settings.smtpHost')} aria-label={t('settings.smtpHost')} value={ch.smtp_host ?? ''} onChange={(e) => updateChannel(ch.id, { smtp_host: e.target.value })} className={inputClass} />
                  <input
                    placeholder={t('settings.port')} aria-label={t('settings.port')}
                    type="number"
                    value={ch.smtp_port ?? ''}
                    onChange={(e) => updateChannel(ch.id, { smtp_port: Number(e.target.value) })}
                    className={inputClass}
                  />
                  <input placeholder={t('settings.username')} aria-label={t('settings.username')} value={ch.smtp_username ?? ''} onChange={(e) => updateChannel(ch.id, { smtp_username: e.target.value })} className={inputClass} />
                  <input
                    placeholder={t('settings.password')} aria-label={t('settings.password')}
                    type="password"
                    value={ch.smtp_password_encrypted ?? ''}
                    onChange={(e) => updateChannel(ch.id, { smtp_password_encrypted: e.target.value })}
                    className={inputClass}
                  />
                  <input placeholder={t('settings.fromAddress')} aria-label={t('settings.fromAddress')} value={ch.smtp_from ?? ''} onChange={(e) => updateChannel(ch.id, { smtp_from: e.target.value })} className={inputClass} />
                  <ListInput
                    placeholder={t('settings.toCommaSeparated')} aria-label={t('settings.toCommaSeparated')}
                    value={ch.smtp_to ?? []}
                    onChange={(smtp_to) => updateChannel(ch.id, { smtp_to })}
                    className={inputClass}
                  />
                </div>
              ) : ch.type === 'pagerduty' || ch.type === 'opsgenie' ? (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  <input
                    placeholder={ch.type === 'pagerduty' ? t('settings.pagerdutyKey') : t('settings.opsgenieKey')} aria-label={ch.type === 'pagerduty' ? t('settings.pagerdutyKey') : t('settings.opsgenieKey')}
                    type="password"
                    autoComplete="off"
                    value={ch.api_key_encrypted ?? ''}
                    onChange={(e) => updateChannel(ch.id, { api_key_encrypted: e.target.value })}
                    className={inputClass}
                  />
                  <input
                    placeholder={t('settings.endpointOptional')} aria-label={t('settings.endpointOptional')}
                    value={ch.endpoint_url ?? ''}
                    onChange={(e) => updateChannel(ch.id, { endpoint_url: e.target.value })}
                    className={inputClass}
                  />
                  <p className="sm:col-span-2 text-[11px] text-muted-foreground">{t('settings.keyKeptHint')}</p>
                </div>
              ) : (
                <input
                  placeholder={t('settings.webhookUrl')} aria-label={t('settings.webhookUrl')}
                  value={ch.webhook_url ?? ''}
                  onChange={(e) => updateChannel(ch.id, { webhook_url: e.target.value })}
                  className={inputClass}
                />
              )}

              <div className="mt-2 flex flex-wrap items-center gap-4 text-xs text-muted-foreground">
                <label className="flex items-center gap-1.5">
                  {t('settings.delivery')}
                  <select
                    value={ch.delivery ?? 'immediate'}
                    onChange={(e) => updateChannel(ch.id, { delivery: e.target.value as 'immediate' | 'digest' })}
                    className="rounded-md border border-border bg-background px-1.5 py-0.5 text-xs text-foreground"
                  >
                    <option value="immediate">{t('settings.deliveryImmediate')}</option>
                    <option value="digest">{t('settings.deliveryDigest')}</option>
                  </select>
                </label>
                {ch.type === 'generic_http' && (
                  <label className="flex items-center gap-1.5" title={t('settings.batchHint')}>
                    <input type="checkbox" checked={!!ch.batch} onChange={(e) => updateChannel(ch.id, { batch: e.target.checked })} />
                    {t('settings.batchMode')}
                  </label>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      <SaveError message={error} />
      <div className="mt-4 flex flex-wrap items-center gap-2">
      <button
        onClick={handleSave}
        disabled={saving || loading || loadFailed}
        className={cn('flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', saving ? 'opacity-60' : 'hover:opacity-90')}
      >
        <Save size={14} /> {saving ? t('common.saving') : t('settings.saveChannels')}
      </button>
      <button
        onClick={handleFlush}
        className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted"
        title={t('settings.flushDigestsHint')}
      >
        <Send size={14} /> {t('settings.flushDigests')}
      </button>
      {dirty && !saving && <span className="text-xs text-diff-update">{t('settings.unsavedChannels')}</span>}
      {saved && !dirty && <SavedNote />}
      </div>
      {digestMsg && <p className="mt-2 text-xs text-muted-foreground">{digestMsg}</p>}
    </section>
  )
}

function RetentionSection() {
  const { t } = useTranslation()
  const [settings, setSettings] = useState<RetentionSettings>({ retention_days: 90, export_before_prune: true, export_dir: '' })
  const [loading, setLoading] = useState(true)
  // Saving after a failed load would overwrite the stored settings with these defaults.
  const [loadFailed, setLoadFailed] = useState(false)
  const [saving, setSaving] = useState(false)
  const [pruneResult, setPruneResult] = useState<PruneResult | null>(null)
  const [pruning, setPruning] = useState(false)
  const [confirmPrune, setConfirmPrune] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [archiveRefresh, setArchiveRefresh] = useState(0)

  function change(patch: Partial<RetentionSettings>) {
    setSettings((s) => ({ ...s, ...patch }))
    setDirty(true)
    setSaved(false)
  }

  useEffect(() => {
    settingsApi
      .getRetention()
      .then(setSettings)
      .catch(() => {
        setLoadFailed(true)
        setError(t('common.loadFailed'))
      })
      .finally(() => setLoading(false))
  }, [])

  async function handleSave() {
    setSaving(true)
    setError(null)
    try {
      await settingsApi.saveRetention(settings)
      setDirty(false)
      setSaved(true)
      // FinDiff may store the folder in another form than it was typed.
      await settingsApi.getRetention().then(setSettings, () => undefined)
      setArchiveRefresh((n) => n + 1)
    } catch (err) {
      setError(t('settings.saveFailed', { error: reason(err, t('login.genericError')) }))
    } finally {
      setSaving(false)
    }
  }

  async function handlePruneNow() {
    setConfirmPrune(false)
    setPruning(true)
    setError(null)
    setPruneResult(null)
    try {
      const result = await settingsApi.pruneNow()
      setPruneResult(result)
      setArchiveRefresh((n) => n + 1)
    } catch (err) {
      setError(t('settings.pruneFailed', { error: reason(err, t('login.genericError')) }))
    } finally {
      setPruning(false)
    }
  }

  if (loading) return <section className={sectionClass}><p className="text-sm text-muted-foreground">{t('common.loading')}</p></section>

  return (
    <section className={sectionClass}>
      <h2 className="mb-1 text-sm font-semibold text-foreground">{t('settings.logRetention')}</h2>
      <p className="mb-4 text-xs text-muted-foreground">{t('settings.logRetentionDesc')}</p>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('settings.retentionWindowDays')}</label>
          <input aria-label={t('settings.retentionWindowDays')}
            type="number"
            min={1}
            value={settings.retention_days}
            onChange={(e) => change({ retention_days: Number(e.target.value) })}
            className={inputClass}
          />
        </div>
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('settings.exportDirectory')}</label>
          <input aria-label={t('settings.exportDirectory')} value={settings.export_dir} onChange={(e) => change({ export_dir: e.target.value })} className={inputClass} />
          <p className="mt-1 text-xs text-muted-foreground">{t('archives.exportDirectoryHint')}</p>
        </div>
      </div>

      <label className="mt-3 flex items-center gap-2 text-sm text-foreground">
        <input
          type="checkbox"
          checked={settings.export_before_prune}
          onChange={(e) => change({ export_before_prune: e.target.checked })}
        />
        {t('settings.exportBeforePrune')}
      </label>

      <div className="mt-4 flex flex-wrap items-center gap-3">
        <button
          onClick={handleSave}
          disabled={saving || loadFailed}
          className={cn('flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', saving ? 'opacity-60' : 'hover:opacity-90')}
        >
          <Save size={14} /> {saving ? t('common.saving') : t('common.save')}
        </button>
        <button
          onClick={() => setConfirmPrune(true)}
          disabled={pruning || dirty || loadFailed} // the server uses the saved number of days, not the one being typed
          title={dirty ? t('settings.pruneSaveFirst') : undefined}
          className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted disabled:opacity-50"
        >
          {pruning ? t('settings.pruning') : t('settings.pruneNow')}
        </button>
        {saved && <SavedNote />}
        {dirty && <span className="text-xs text-diff-update">{t('settings.pruneSaveFirst')}</span>}
      </div>
      <SaveError message={error} />
      <ConfirmDialog
        open={confirmPrune}
        danger
        title={t('settings.pruneTitle')}
        message={t('settings.pruneConfirm', { count: settings.retention_days })}
        confirmLabel={t('settings.pruneAction')}
        onConfirm={handlePruneNow}
        onCancel={() => setConfirmPrune(false)}
      />

      {pruneResult && (
        <p role="status" className="mt-3 text-xs text-muted-foreground">
          {t('settings.removedSummary', { diffCount: pruneResult.DiffEventsDeleted, snapshotCount: pruneResult.SnapshotsDeleted, days: pruneResult.RetentionDays })}
          {pruneResult.ExportedFile && t('settings.exportedTo', { file: pruneResult.ExportedFile })}
        </p>
      )}
      <RetentionArchives refresh={archiveRefresh} />
    </section>
  )
}

const PROVIDERS = [
  { value: 'lmstudio', label: 'LM Studio (local)' },
  { value: 'ollama', label: 'Ollama (local)' },
  { value: 'openai', label: 'OpenAI (cloud)' },
  { value: 'anthropic', label: 'Anthropic Claude (cloud)' },
  { value: 'gemini', label: 'Google Gemini (cloud)' },
  { value: 'custom', label: 'Custom OpenAI-compatible endpoint' },
]

const LOCAL_PROVIDERS = new Set(['lmstudio', 'ollama', 'custom'])

function AISection() {
  const { t } = useTranslation()
  const [settings, setSettings] = useState<AISettings>({
    provider: 'lmstudio',
    base_url: '',
    model: '',
    enabled: false,
    has_key: false,
    chat_retention_days: 30,
    max_upload_mb: 100,
  })
  // What the stored key belongs to: another provider or address needs its own key.
  const [stored, setStored] = useState({ provider: '', base_url: '' })
  function remember(s: AISettings) {
    setStored({ provider: s.provider, base_url: s.base_url })
    return s
  }
  const [apiKey, setApiKey] = useState('')
  const [loading, setLoading] = useState(true)
  // Saving after a failed load would overwrite the stored settings with these defaults.
  const [loadFailed, setLoadFailed] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    settingsApi
      .getAI().then(remember)
      .then(setSettings)
      .catch(() => {
        setLoadFailed(true)
        setError(t('common.loadFailed'))
      })
      .finally(() => setLoading(false))
  }, [])

  async function handleSave() {
    setSaving(true)
    setSaved(false)
    setError(null)
    try {
      await settingsApi.saveAI({
        provider: settings.provider,
        base_url: settings.base_url,
        model: settings.model,
        enabled: settings.enabled,
        api_key: apiKey || undefined,
        chat_retention_days: settings.chat_retention_days,
        max_upload_mb: settings.max_upload_mb,
      })
      setApiKey('')
      setSettings(remember(await settingsApi.getAI()))
      setSaved(true)
    } catch (err) {
      setError(t('settings.saveFailed', { error: reason(err, t('login.genericError')) }))
    } finally {
      setSaving(false)
    }
  }

  if (loading) return <section className={sectionClass}><p className="text-sm text-muted-foreground">{t('common.loading')}</p></section>

  const needsBaseURL = LOCAL_PROVIDERS.has(settings.provider)
  const keyIsStored = settings.has_key && settings.provider === stored.provider && settings.base_url === stored.base_url
  const needsKey = !LOCAL_PROVIDERS.has(settings.provider) || settings.provider === 'custom'
  // The server refuses to save this; a custom server that is chosen anew may work without a key.
  const keyMissing = needsKey && settings.has_key && !keyIsStored && !apiKey && (settings.provider !== 'custom' || stored.provider === 'custom')

  return (
    <section className={sectionClass}>
      <h2 className="mb-1 text-sm font-semibold text-foreground">{t('settings.aiCopilot')}</h2>
      <p className="mb-4 text-xs text-muted-foreground">{t('settings.aiCopilotDesc')}</p>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('settings.provider')}</label>
          <select aria-label={t('settings.provider')} value={settings.provider} onChange={(e) => setSettings({ ...settings, provider: e.target.value, base_url: e.target.value === stored.provider ? stored.base_url : '' })} className={inputClass}>
            {PROVIDERS.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('settings.model')}</label>
          <input aria-label={t('settings.model')}
            value={settings.model}
            onChange={(e) => setSettings({ ...settings, model: e.target.value })}
            placeholder={settings.provider === 'lmstudio' ? 'qwen2.5-3b-instruct (as shown in LM Studio)' : 'e.g. gpt-4o, claude-sonnet-5, gemini-2.0-flash'}
            className={inputClass}
          />
        </div>
        {needsBaseURL && (
          <div className="sm:col-span-2">
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('settings.baseUrl')}</label>
            <input aria-label={t('settings.baseUrl')}
              value={settings.base_url}
              onChange={(e) => setSettings({ ...settings, base_url: e.target.value })}
              placeholder={settings.provider === 'lmstudio' ? 'http://localhost:1234' : settings.provider === 'ollama' ? 'http://localhost:11434' : 'http://your-server:port'}
              className={inputClass}
            />
          </div>
        )}
        {needsKey && (
          <div className="sm:col-span-2">
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">
              {t('settings.apiKey')} {keyIsStored && <span className="text-diff-insert">{t('settings.apiKeyCurrentlySet')}</span>}
            </label>
            <input aria-label={t('settings.apiKey')} type="password" value={apiKey} onChange={(e) => setApiKey(e.target.value)} className={inputClass} />
            {keyMissing && <p role="alert" className="mt-1 text-xs text-diff-delete">{t('settings.aiKeyAgain')}</p>}
          </div>
        )}
      </div>

      <label className="mt-3 flex items-center gap-2 text-sm text-foreground">
        <input type="checkbox" checked={settings.enabled} onChange={(e) => setSettings({ ...settings, enabled: e.target.checked })} />
        {t('settings.enableAICopilot')}
      </label>

      <div className="mt-4 grid grid-cols-1 sm:grid-cols-2 gap-4 border-t border-border pt-4">
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('ai.chatRetentionLabel')}</label>
          <input aria-label={t('ai.chatRetentionLabel')}
            type="number"
            min={1}
            value={settings.chat_retention_days}
            onChange={(e) => setSettings({ ...settings, chat_retention_days: Number(e.target.value) })}
            className={inputClass}
          />
          <p className="mt-1 text-[11px] text-muted-foreground">{t('ai.chatRetentionHint')}</p>
        </div>
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('ai.maxUploadLabel')}</label>
          <input aria-label={t('ai.maxUploadLabel')}
            type="number"
            min={1}
            value={settings.max_upload_mb}
            onChange={(e) => setSettings({ ...settings, max_upload_mb: Number(e.target.value) })}
            className={inputClass}
          />
          <p className="mt-1 text-[11px] text-muted-foreground">{t('ai.maxUploadHint')}</p>
        </div>
      </div>

      <button
        onClick={handleSave}
        disabled={saving || loadFailed}
        className={cn('mt-4 flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', saving ? 'opacity-60' : 'hover:opacity-90')}
      >
        <Save size={14} /> {saving ? t('common.saving') : t('common.save')}
      </button>
      {saved && <div className="mt-2"><SavedNote /></div>}
      <SaveError message={error} />
    </section>
  )
}

// A plain link, not a fetch: the browser saves the file via the server's
// Content-Disposition header, and nothing is held in JS memory.
function BackupSection() {
  const { t } = useTranslation()
  return (
    <section className={sectionClass}>
      <h2 className="text-sm font-semibold text-foreground">{t('backup.title')}</h2>
      <p className="mt-1 text-xs text-muted-foreground">{t('backup.description')}</p>
      <a
        href="/api/admin/backup"
        className="mt-3 inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted"
      >
        <Download size={14} /> {t('backup.download')}
      </a>
      <p className="mt-3 text-xs text-muted-foreground">{t('backup.warning')}</p>
    </section>
  )
}

const CHANGE_TYPES = ['INSERT', 'UPDATE', 'DELETE'] as const

function toggle(list: string[] | undefined, value: string): string[] {
  const cur = list ?? []
  return cur.includes(value) ? cur.filter((v) => v !== value) : [...cur, value]
}

function AlertRulesSection() {
  const { t } = useTranslation()
  const { databases } = useDatabases()
  const [rules, setRules] = useState<AlertRule[]>([])
  const [channels, setChannels] = useState<WebhookChannel[]>([])
  const [loading, setLoading] = useState(true)
  // Saving after a failed load would overwrite the stored settings with these defaults.
  const [loadFailed, setLoadFailed] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    Promise.all([settingsApi.listAlertRules(), settingsApi.listWebhooks()])
      .then(([r, c]) => {
        setRules(r ?? [])
        setChannels(c ?? [])
      })
      .catch(() => {
        setLoadFailed(true)
        setError(t('common.loadFailed'))
      })
      .finally(() => setLoading(false))
  }, [])

  function update(id: string, patch: Partial<AlertRule>) {
    setSaved(false)
    setRules((rs) => rs.map((r) => (r.id === id ? { ...r, ...patch } : r)))
  }

  function add() {
    setSaved(false)
    setRules((rs) => [...rs, { id: newId(), name: t('alertRules.newRule'), enabled: true }])
  }

  async function save() {
    setSaving(true)
    setError(null)
    try {
      await settingsApi.saveAlertRules(rules)
      setSaved(true)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('alertRules.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  const chip = (active: boolean) =>
    cn('rounded-full border px-2 py-0.5 text-xs', active ? 'border-primary bg-primary/10 text-primary' : 'border-border text-muted-foreground hover:bg-muted')

  return (
    <section className={sectionClass}>
      <div className="mb-4 flex items-center justify-between gap-3">
        <div>
          <h2 className="text-sm font-semibold text-foreground">{t('alertRules.title')}</h2>
          <p className="text-xs text-muted-foreground">{rules.length === 0 ? t('alertRules.descriptionNone') : t('alertRules.descriptionSome')}</p>
        </div>
        <button onClick={add} className="flex shrink-0 whitespace-nowrap items-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted">
          <Plus size={12} /> {t('alertRules.addRule')}
        </button>
      </div>

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : (
        <div className="space-y-3">
          {rules.map((r) => (
            <div key={r.id} className="space-y-2 rounded-md border border-border p-3">
              <div className="flex items-center gap-2">
                <input type="checkbox" checked={r.enabled} onChange={(e) => update(r.id, { enabled: e.target.checked })} aria-label={t('alertRules.enabled')} />
                <input
                  value={r.name}
                  onChange={(e) => update(r.id, { name: e.target.value })}
                  aria-label={t('alertRules.name')}
                  className="flex-1 rounded border border-transparent bg-transparent px-1 text-sm font-medium outline-none focus:border-border focus:bg-background"
                />
                <button
                  onClick={() => {
                    setSaved(false)
                    setRules((rs) => rs.filter((x) => x.id !== r.id))
                  }}
                  className="text-muted-foreground hover:text-diff-delete"
                  title={t('settings.remove')}
                  aria-label={`${t('settings.remove')}: ${r.name}`}
                >
                  <Trash2 size={14} />
                </button>
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs text-muted-foreground">{t('alertRules.changeTypes')}</span>
                {CHANGE_TYPES.map((ct) => (
                  <button key={ct} aria-pressed={!!r.change_types?.includes(ct)} onClick={() => update(r.id, { change_types: toggle(r.change_types, ct) })} className={chip(!!r.change_types?.includes(ct))}>
                    {ct}
                  </button>
                ))}
                <span className="ml-1 text-[11px] text-muted-foreground">{t('alertRules.anyIfNone')}</span>
              </div>

              {databases.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-xs text-muted-foreground">{t('alertRules.databases')}</span>
                  {databases.map((d) => (
                    <button key={d.id} aria-pressed={!!r.database_ids?.includes(d.id)} onClick={() => update(r.id, { database_ids: toggle(r.database_ids, d.id) })} className={chip(!!r.database_ids?.includes(d.id))}>
                      {d.name}
                    </button>
                  ))}
                  <span className="ml-1 text-[11px] text-muted-foreground">{t('alertRules.anyIfNone')}</span>
                </div>
              )}

              <div className="flex items-center gap-2">
                <span className="text-xs text-muted-foreground">{t('alertRules.tables')}</span>
                <ListInput
                  aria-label={t('alertRules.tables')}
                  placeholder={t('alertRules.tablesPlaceholder')}
                  value={r.table_names ?? []}
                  onChange={(table_names) => update(r.id, { table_names })}
                  className={cn(inputClass, 'max-w-sm')}
                />
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs text-muted-foreground">{t('alertRules.sendTo')}</span>
                {channels.map((c) => (
                  <button key={c.id} aria-pressed={!!r.channel_ids?.includes(c.id)} onClick={() => update(r.id, { channel_ids: toggle(r.channel_ids, c.id) })} className={chip(!!r.channel_ids?.includes(c.id))}>
                    {c.name}
                  </button>
                ))}
                <span className="ml-1 text-[11px] text-muted-foreground">{channels.length === 0 ? t('alertRules.noChannels') : t('alertRules.allChannelsIfNone')}</span>
              </div>

              <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
                <input type="checkbox" checked={!!r.include_expected} onChange={(e) => update(r.id, { include_expected: e.target.checked })} />
                {t('alertRules.includeExpected')}
              </label>
            </div>
          ))}
        </div>
      )}

      {error && <p role="alert" className="mt-3 text-xs text-diff-delete">{error}</p>}
      <button
        onClick={save}
        disabled={saving || loading || loadFailed}
        className={cn('mt-4 flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', saving ? 'opacity-60' : 'hover:opacity-90')}
      >
        <Save size={14} /> {saving ? t('common.saving') : t('alertRules.save')}
      </button>
      {saved && <p role="status" className="mt-2 text-xs text-diff-insert">{t('alertRules.saved')}</p>}
    </section>
  )
}

type Enrolment = { secret: string; uri: string; qr: string }

function TwoFactorSection() {
  const { t } = useTranslation()
  const { user, refreshUser } = useAuth()
  const [enrolment, setEnrolment] = useState<Enrolment | null>(null)
  const [code, setCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [acknowledged, setAcknowledged] = useState(false)
  const [copied, setCopied] = useState(false)
  const [showDisable, setShowDisable] = useState(false)
  const [password, setPassword] = useState('')
  const [disableFactor, setDisableFactor] = useState('')
  const [useRecovery, setUseRecovery] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const enabled = !!user?.totp_enabled

  async function startSetup() {
    setError(null)
    setBusy(true)
    try {
      const { secret, uri } = await twoFactorApi.setup()
      const qr = await QRCode.toDataURL(uri, { margin: 1, width: 192 })
      setEnrolment({ secret, uri, qr })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('twoFactor.genericError'))
    } finally {
      setBusy(false)
    }
  }

  async function confirmEnable() {
    setError(null)
    setBusy(true)
    try {
      const { recovery_codes } = await twoFactorApi.enable(code.trim())
      setRecoveryCodes(recovery_codes)
      setEnrolment(null)
      setCode('')
      setAcknowledged(false)
      await refreshUser()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('twoFactor.genericError'))
    } finally {
      setBusy(false)
    }
  }

  async function confirmDisable() {
    setError(null)
    setBusy(true)
    try {
      await twoFactorApi.disable({ password, ...(useRecovery ? { recovery_code: disableFactor } : { code: disableFactor.trim() }) })
      setShowDisable(false)
      setPassword('')
      setDisableFactor('')
      await refreshUser()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('twoFactor.genericError'))
    } finally {
      setBusy(false)
    }
  }

  function downloadCodes() {
    if (!recoveryCodes) return
    const blob = new Blob([`FinDiff recovery codes for ${user?.username}\n\n${recoveryCodes.join('\n')}\n`], { type: 'text/plain' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'findiff-recovery-codes.txt'
    a.click()
    URL.revokeObjectURL(a.href)
  }

  // Recovery codes are shown exactly once, so this view must be dismissed
  // deliberately: it blocks everything else until the user confirms a copy.
  if (recoveryCodes) {
    return (
      <section className={sectionClass}>
        <h2 className="mb-1 text-sm font-semibold text-foreground">{t('twoFactor.recoveryTitle')}</h2>
        <p className="mb-3 text-xs text-muted-foreground">{t('twoFactor.recoveryIntro')}</p>
        <ul className="mb-3 grid max-w-sm grid-cols-2 gap-2 rounded-md border border-border bg-muted p-3 font-mono text-sm" aria-label={t('twoFactor.recoveryTitle')}>
          {recoveryCodes.map((c) => (
            <li key={c}>{c}</li>
          ))}
        </ul>
        <div className="mb-3 flex gap-2">
          <button onClick={() => copyText(recoveryCodes.join('\n')).then(setCopied)} className="rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted">
            {copied ? t('common.copied') : t('twoFactor.copy')}
          </button>
          <button onClick={downloadCodes} className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted">
            <Download size={14} /> {t('twoFactor.download')}
          </button>
        </div>
        <label className="mb-3 flex items-center gap-2 text-sm text-foreground">
          <input type="checkbox" checked={acknowledged} onChange={(e) => setAcknowledged(e.target.checked)} />
          {t('twoFactor.saved')}
        </label>
        <button
          onClick={() => setRecoveryCodes(null)}
          disabled={!acknowledged}
          className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground disabled:opacity-50"
        >
          {t('twoFactor.done')}
        </button>
      </section>
    )
  }

  return (
    <section className={sectionClass}>
      <div className="mb-1 flex items-center gap-2">
        <h2 className="text-sm font-semibold text-foreground">{t('twoFactor.title')}</h2>
        {enabled && (
          <span className="inline-flex items-center gap-1 rounded bg-diff-insert-bg px-1.5 py-0.5 text-[11px] font-medium text-diff-insert">
            <ShieldCheck size={11} /> {t('twoFactor.on')}
          </span>
        )}
      </div>
      <p className="mb-4 text-xs text-muted-foreground">{enabled ? t('twoFactor.descriptionOn') : t('twoFactor.descriptionOff')}</p>

      {enabled && (user?.recovery_codes_left ?? 0) <= 2 && (
        <p className="mb-3 rounded-md bg-diff-update-bg px-3 py-2 text-xs text-diff-update">
          {t('twoFactor.fewCodesLeft', { count: user?.recovery_codes_left ?? 0 })}
        </p>
      )}

      {error && <p className="mb-3 text-xs text-diff-delete">{error}</p>}

      {!enabled && !enrolment && (
        <button onClick={startSetup} disabled={busy} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50">
          {t('twoFactor.setUp')}
        </button>
      )}

      {!enabled && enrolment && (
        <div className="max-w-sm space-y-3">
          <p className="text-xs text-muted-foreground">{t('twoFactor.scan')}</p>
          <img src={enrolment.qr} alt={t('twoFactor.qrAlt')} width={192} height={192} className="rounded-md border border-border bg-white" />
          <div>
            <div className="mb-1 text-xs text-muted-foreground">{t('twoFactor.manualKey')}</div>
            <code className="block break-all rounded bg-muted px-2 py-1 font-mono text-xs">{enrolment.secret}</code>
          </div>
          <div>
            <label htmlFor="enable-code" className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('twoFactor.enterCode')}</label>
            <input id="enable-code" value={code} onChange={(e) => setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={7} className={cn(inputClass, 'font-mono tracking-widest')} />
          </div>
          <div className="flex gap-2">
            <button onClick={confirmEnable} disabled={busy || code.replace(/\s/g, '').length !== 6} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50">
              {t('twoFactor.verify')}
            </button>
            <button onClick={() => { setEnrolment(null); setCode(''); setError(null) }} className="rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted">
              {t('common.cancel')}
            </button>
          </div>
        </div>
      )}

      {enabled && !showDisable && (
        <button onClick={() => { setShowDisable(true); setError(null) }} className="rounded-md border border-border px-3 py-1.5 text-sm text-diff-delete hover:bg-muted">
          {t('twoFactor.disable')}
        </button>
      )}

      {enabled && showDisable && (
        <div className="max-w-sm space-y-3">
          <p className="text-xs text-muted-foreground">{t('twoFactor.disableHint')}</p>
          <div>
            <label htmlFor="disable-password" className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('twoFactor.currentPassword')}</label>
            <input id="disable-password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className={inputClass} />
          </div>
          <div>
            <label htmlFor="disable-factor" className="mb-1.5 block text-xs font-medium text-muted-foreground">{useRecovery ? t('twoFactor.recoveryCode') : t('twoFactor.enterCode')}</label>
            <input id="disable-factor" value={disableFactor} onChange={(e) => setDisableFactor(e.target.value)} autoComplete="one-time-code" className={cn(inputClass, 'font-mono')} />
            <button type="button" onClick={() => { setUseRecovery((v) => !v); setDisableFactor('') }} className="mt-1 text-xs text-primary hover:underline">
              {useRecovery ? t('twoFactor.useApp') : t('twoFactor.useRecovery')}
            </button>
          </div>
          <div className="flex gap-2">
            <button onClick={confirmDisable} disabled={busy || !password || !disableFactor} className="rounded-md bg-diff-delete px-3 py-1.5 text-sm font-medium text-white hover:opacity-90 disabled:opacity-50">
              {t('twoFactor.disableConfirm')}
            </button>
            <button onClick={() => { setShowDisable(false); setPassword(''); setDisableFactor(''); setError(null) }} className="rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted">
              {t('common.cancel')}
            </button>
          </div>
        </div>
      )}
    </section>
  )
}
