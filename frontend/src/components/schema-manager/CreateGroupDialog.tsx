// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'

export default function CreateGroupDialog({
  open,
  defaultName,
  memberCount,
  onCreate,
  onCancel,
}: {
  open: boolean
  defaultName: string
  memberCount: number
  onCreate: (name: string) => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const [name, setName] = useState(defaultName)

  useEffect(() => {
    if (open) setName(defaultName)
  }, [open, defaultName])

  function handleSubmit() {
    if (!name.trim()) return
    onCreate(name.trim())
  }

  return (
    <Modal
      open={open}
      onClose={onCancel}
      title={t('schemaManager.createGroupTitle')}
      footer={
        <>
          <button onClick={onCancel} className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
            {t('common.cancel')}
          </button>
          <button onClick={handleSubmit} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
            {t('schemaManager.createGroupAction')}
          </button>
        </>
      }
    >
      <p className="mb-3 text-xs text-muted-foreground">{t('schemaManager.createGroupHint', { count: memberCount })}</p>
      <input
        autoFocus
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => e.key === 'Enter' && handleSubmit()}
        className="w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2"
      />
    </Modal>
  )
}
