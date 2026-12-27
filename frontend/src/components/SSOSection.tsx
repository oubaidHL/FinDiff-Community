// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Copy } from 'lucide-react'
import { ssoApi, splitList, type SSOConfig } from '@/api/sso'
import { copyText } from '@/lib/clipboard'
import { ApiError } from '@/api/client'
import type { Role } from '@/api/auth'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'

const EMPTY: SSOConfig = {
  enabled: false,
  issuer: '',
  client_id: '',
  button_label: 'Single sign-on',
  scopes: ['openid', 'email', 'profile'],
  allowed_domains: [],
  auto_provision: false,
  default_role: 'viewer',
  link_by_verified_email: false,
  groups_claim: 'groups',
  admin_groups: [],
  editor_groups: [],
  viewer_groups: [],
  deny_unmapped: false,
}

const join = (l: string[] | null | undefined) => (l ?? []).join(', ')

// OpenID Connect sign-in settings (admin). The client secret is write-only.
export default function SSOSection() {
  const { t } = useTranslation()
  const [cfg, setCfg] = useState<SSOConfig>(EMPTY)
  const [redirectUri, setRedirectUri] = useState('')
  const [secret, setSecret] = useState('')
  const [text, setText] = useState({ scopes: '', domains: '', admin: '', editor: '', viewer: '' })
  const [busy, setBusy] = useState<'save' | 'test' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)
  // Saving before the stored settings are here would overwrite them with the empty form.
  const [loaded, setLoaded] = useState(false)

  useEffect(() => {
    ssoApi
      .get()
      .then(({ config, redirect_uri }) => {
        setCfg(config)
        setLoaded(true)
        setRedirectUri(redirect_uri)
        setText({ scopes: join(config.scopes), domains: join(config.allowed_domains), admin: join(config.admin_groups), editor: join(config.editor_groups), viewer: join(config.viewer_groups) })
      })
      .catch(() => setError(t('sso.loadFailed')))
  }, [t])

  const patch = (p: Partial<SSOConfig>) => {
    setNote(null)
    setCfg((c) => ({ ...c, ...p }))
  }

  function payload(): SSOConfig {
    return {
      ...cfg,
      client_secret: secret || undefined,
      scopes: splitList(text.scopes),
      allowed_domains: splitList(text.domains),
      admin_groups: splitList(text.admin),
      editor_groups: splitList(text.editor),
      viewer_groups: splitList(text.viewer),
    }
  }

  async function save() {
    setBusy('save')
    setError(null)
    setNote(null)
    try {
      await ssoApi.save(payload())
      setSecret('')
      setCfg((c) => ({ ...c, has_secret: c.has_secret || !!secret }))
      setNote(t('sso.saved'))
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('sso.saveFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function test() {
    setBusy('test')
    setError(null)
    setNote(null)
    try {
      await ssoApi.test(cfg.issuer)
      setNote(t('sso.testOk'))
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('sso.testFailed'))
    } finally {
      setBusy(null)
    }
  }

  return (
    <section aria-labelledby="sso-title" className="rounded-lg border border-border bg-card p-4">
      <h2 id="sso-title" className="text-sm font-semibold text-foreground">
        {t('sso.title')}
      </h2>
      <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{t('sso.description')}</p>

      <div className="mt-4 space-y-4">
        <div className="rounded-md border border-border px-3 py-2 text-sm">
          <p className="text-xs font-medium text-muted-foreground">{t('sso.redirectUri')}</p>
          <div className="mt-1 flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all text-xs">{redirectUri}</code>
            <button
              type="button"
              aria-label={t('common.copy')}
              className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
              onClick={() => copyText(redirectUri).then(setCopied)}
            >
              <Copy size={14} />
            </button>
          </div>
          <p className="mt-1 text-xs text-muted-foreground" role="status">
            {copied ? t('common.copied') : t('sso.redirectHint')}
          </p>
        </div>

        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={cfg.enabled} onChange={(e) => patch({ enabled: e.target.checked })} />
          {t('sso.enabled')}
        </label>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('sso.issuer')} hint={t('sso.issuerHelp')}>
            {(id) => <input id={id} value={cfg.issuer} onChange={(e) => patch({ issuer: e.target.value })} placeholder="https://idp.example.com" className={inputClass} />}
          </Field>
          <Field label={t('sso.buttonLabel')}>{(id) => <input id={id} value={cfg.button_label} onChange={(e) => patch({ button_label: e.target.value })} className={inputClass} />}</Field>
          <Field label={t('sso.clientId')}>{(id) => <input id={id} value={cfg.client_id} onChange={(e) => patch({ client_id: e.target.value })} autoComplete="off" className={inputClass} />}</Field>
          <Field label={t('sso.clientSecret')} hint={cfg.has_secret ? t('sso.secretKept') : undefined}>
            {(id) => <input id={id} type="password" value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="new-password" className={inputClass} />}
          </Field>
          <Field label={t('sso.scopes')} hint={t('sso.scopesHelp')}>{(id) => <input id={id} value={text.scopes} onChange={(e) => setText({ ...text, scopes: e.target.value })} className={inputClass} />}</Field>
          <Field label={t('sso.allowedDomains')} hint={t('sso.allowedDomainsHelp')}>
            {(id) => <input id={id} value={text.domains} onChange={(e) => setText({ ...text, domains: e.target.value })} placeholder="example.com" className={inputClass} />}
          </Field>
        </div>

        <fieldset className="space-y-3 rounded-md border border-border p-3">
          <legend className="px-1 text-xs font-medium text-muted-foreground">{t('sso.accounts')}</legend>
          <label className="flex items-start gap-2 text-sm">
            <input className="mt-1" type="checkbox" checked={cfg.auto_provision} onChange={(e) => patch({ auto_provision: e.target.checked })} />
            <span>
              {t('sso.autoProvision')}
              <span className="block text-xs text-muted-foreground">{t('sso.autoProvisionHelp')}</span>
            </span>
          </label>
          <Field label={t('sso.defaultRole')}>
            {(id) => (
              <select id={id} value={cfg.default_role} onChange={(e) => patch({ default_role: e.target.value as Role })} className={`${inputClass} max-w-xs`}>
                <option value="viewer">viewer</option>
                <option value="editor">editor</option>
                <option value="admin">admin</option>
              </select>
            )}
          </Field>
          <label className="flex items-start gap-2 text-sm">
            <input className="mt-1" type="checkbox" checked={cfg.link_by_verified_email} onChange={(e) => patch({ link_by_verified_email: e.target.checked })} />
            <span>
              {t('sso.linkByEmail')}
              <span className="block text-xs text-diff-update">{t('sso.linkByEmailWarning')}</span>
            </span>
          </label>
        </fieldset>

        <fieldset className="space-y-3 rounded-md border border-border p-3">
          <legend className="px-1 text-xs font-medium text-muted-foreground">{t('sso.groupMapping')}</legend>
          <p className="text-xs text-muted-foreground">{t('sso.groupMappingHelp')}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('sso.groupsClaim')}>{(id) => <input id={id} value={cfg.groups_claim} onChange={(e) => patch({ groups_claim: e.target.value })} className={inputClass} />}</Field>
            <Field label={t('sso.adminGroups')}>{(id) => <input id={id} value={text.admin} onChange={(e) => setText({ ...text, admin: e.target.value })} className={inputClass} />}</Field>
            <Field label={t('sso.editorGroups')}>{(id) => <input id={id} value={text.editor} onChange={(e) => setText({ ...text, editor: e.target.value })} className={inputClass} />}</Field>
            <Field label={t('sso.viewerGroups')}>{(id) => <input id={id} value={text.viewer} onChange={(e) => setText({ ...text, viewer: e.target.value })} className={inputClass} />}</Field>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={cfg.deny_unmapped} onChange={(e) => patch({ deny_unmapped: e.target.checked })} />
            {t('sso.denyUnmapped')}
          </label>
        </fieldset>

        <ErrorNote message={error} />
        {note && (
          <p role="status" className="text-sm text-diff-insert">
            {note}
          </p>
        )}
        <div className="flex gap-2">
          <button onClick={save} disabled={!loaded || busy !== null} className={btnPrimary}>
            {busy === 'save' ? t('common.saving') : t('common.save')}
          </button>
          <button onClick={test} disabled={busy !== null || !cfg.issuer} className={btnSecondary}>
            {busy === 'test' ? t('sso.testing') : t('sso.test')}
          </button>
        </div>
      </div>
    </section>
  )
}
