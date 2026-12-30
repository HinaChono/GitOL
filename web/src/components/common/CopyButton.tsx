import * as React from 'react'
import { Check, Copy } from 'lucide-react'
import { toast } from 'sonner'
import { Button, type ButtonProps } from '@/components/ui/button'
import { useI18n } from '@/i18n'
import { copyText } from '@/lib/utils'

interface CopyButtonProps extends Omit<ButtonProps, 'onClick' | 'children'> {
  text: string
  label?: string
  iconOnly?: boolean
}

export function CopyButton({ text, label, iconOnly = false, variant = 'outline', size = 'sm', className, ...props }: CopyButtonProps) {
  const { t } = useI18n()
  const [copied, setCopied] = React.useState(false)
  const timer = React.useRef<number | null>(null)
  React.useEffect(() => () => { if (timer.current) window.clearTimeout(timer.current) }, [])

  async function onCopy() {
    const ok = await copyText(text)
    if (!ok) {
      toast.error(t('common.copyFailed'))
      return
    }
    setCopied(true)
    if (timer.current) window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setCopied(false), 1800)
  }

  return (
    <Button
      type="button"
      variant={variant}
      size={iconOnly ? 'icon-sm' : size}
      className={className}
      onClick={onCopy}
      aria-label={label ?? t('common.copy')}
      title={label ?? t('common.copy')}
      {...props}
    >
      {copied ? <Check className="size-3.5 text-primary" /> : <Copy className="size-3.5" />}
      {!iconOnly && <span>{copied ? t('common.copied') : (label ?? t('common.copy'))}</span>}
    </Button>
  )
}
