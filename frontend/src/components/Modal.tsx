import type { PropsWithChildren } from 'react'

type ModalProps = PropsWithChildren<{
  title: string
  onClose: () => void
}>

export function Modal({ title, onClose, children }: ModalProps) {
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/55 px-4 py-8">
      <div className="w-full max-w-xl rounded-[28px] border border-white/10 bg-[var(--surface)] p-6 shadow-2xl shadow-slate-950/30">
        <div className="mb-4 flex items-center justify-between gap-4">
          <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">{title}</h2>
          <button
            type="button"
            className="rounded-full border border-[var(--border)] px-3 py-1 text-sm text-[var(--text-muted)] transition hover:border-[var(--accent)] hover:text-[var(--text-strong)]"
            onClick={onClose}
          >
            Close
          </button>
        </div>
        {children}
      </div>
    </div>
  )
}
