import { GitBranch, KeyRound, Terminal } from 'lucide-react'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { CopyButton } from '@/components/common/CopyButton'
import { useI18n } from '@/i18n'

export function CloneDialog({ open, onOpenChange, url }: { open: boolean; onOpenChange: (open: boolean) => void; url: string }) {
  const { t } = useI18n()
  const cmd = `git clone ${url}`
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t('repo.cloneTitle')}</DialogTitle>
          <DialogDescription>{t('repo.cloneDesc')}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2">
            <GitBranch className="size-4 shrink-0 text-primary" />
            <code className="min-w-0 flex-1 break-all text-xs font-medium">{url}</code>
            <CopyButton text={url} iconOnly variant="ghost" />
          </div>
          <div className="flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2">
            <Terminal className="size-4 shrink-0 text-muted-foreground" />
            <code className="min-w-0 flex-1 break-all text-xs">{cmd}</code>
            <CopyButton text={cmd} iconOnly variant="ghost" />
          </div>
          <p className="flex items-start gap-2 rounded-lg border border-signal/35 bg-signal/10 px-3 py-2.5 text-xs leading-relaxed text-foreground">
            <KeyRound className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
            <span>{t('repo.cloneAuthNote')}</span>
          </p>
        </div>
        <div className="flex justify-end">
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
