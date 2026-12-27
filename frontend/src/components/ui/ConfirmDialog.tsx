// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import Modal from './Modal'
import { cn } from '@/lib/utils'

export default function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel,
  danger = false,
  onConfirm,
  onCancel,
}: {
  open: boolean
  title: string
  message: string
  confirmLabel?: string
  danger?: boolean
  onConfirm: () => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  return (
    <Modal
      open={open}
      onClose={onCancel}
      title={title}
      footer={
        <>
          <button onClick={onCancel} data-autofocus className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
            {t('common.cancel')}
          </button>
          <button
            onClick={onConfirm}
            className={cn(
              'rounded-md px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90',
              danger ? 'bg-diff-delete' : 'bg-primary',
            )}
          >
            {confirmLabel ?? t('common.confirm')}
          </button>
        </>
      }
    >
      <p className="text-sm text-muted-foreground">{message}</p>
    </Modal>
  )
}
