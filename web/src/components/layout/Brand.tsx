import { cn } from '@/lib/utils'
import { useI18n } from '@/i18n'

export function BrandMark({ className, decorative = false }: { className?: string; decorative?: boolean }) {
  return (
    <svg viewBox="0 0 64 64" className={cn('size-9 shrink-0', className)} aria-hidden={decorative ? true : undefined} role={decorative ? undefined : 'img'} aria-label={decorative ? undefined : 'GitOL'}>
      <rect x="1" y="1" width="62" height="62" rx="17" fill="#0A0A0A" />
      <rect x="1.75" y="1.75" width="60.5" height="60.5" rx="16.25" fill="none" stroke="rgba(255,255,255,0.18)" strokeWidth="1.5" />
      <path d="M25 19v19.5c0 6.2 5.2 7.5 14 7.5" fill="none" stroke="#FAFAFA" strokeWidth="4.2" strokeLinecap="round" strokeLinejoin="round" />
      <path d="M25 34.5c4.2 0 6.8-2.4 10.5-5.6 1.7-1.5 3.4-2.4 5.5-2.4" fill="none" stroke="#FAFAFA" strokeWidth="4.2" strokeLinecap="round" strokeLinejoin="round" opacity="0.72" />
      <circle cx="25" cy="18" r="5.5" fill="#FAFAFA" />
      <circle cx="43" cy="26" r="4.5" fill="#0A0A0A" stroke="#FAFAFA" strokeWidth="3.5" />
      <circle cx="43" cy="46" r="5.5" fill="#FAFAFA" />
    </svg>
  )
}

export function BrandLockup({ compact = false, className }: { compact?: boolean; className?: string }) {
  const { t } = useI18n()
  return (
    <div className={cn('flex items-center gap-2.5', className)}>
      <BrandMark className={compact ? 'size-8' : 'size-9'} decorative />
      <div className="flex min-w-0 flex-col">
        <span className={cn('font-display font-bold leading-none tracking-tight', compact ? 'text-lg' : 'text-[1.25rem]')}>GitOL</span>
        {!compact && <span className="mt-1 hidden text-[10.5px] font-medium tracking-wide text-muted-foreground lg:block">{t('common.tagline')}</span>}
      </div>
    </div>
  )
}
