import { Check, Globe, Monitor, Moon, Palette, Sun } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useI18n, type Lang } from '@/i18n'
import { useTheme, type Theme } from '@/app/theme'
import { cn } from '@/lib/utils'

export function LanguageMenu({ onDark = false }: { onDark?: boolean }) {
  const { lang, setLang, t } = useI18n()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          className={cn('h-9 gap-1.5 px-2.5 font-medium', onDark ? 'text-sidebar-muted hover:bg-sidebar-accent hover:text-sidebar-foreground' : 'text-muted-foreground hover:text-foreground')}
          aria-label={t('common.language')}
        >
          <Globe className="size-4" />
          <span className="text-xs">{lang === 'zh-CN' ? '中文' : 'EN'}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top">
        <DropdownMenuLabel>{t('common.language')}</DropdownMenuLabel>
        <DropdownMenuItem onSelect={() => setLang('en' as Lang)}>
          {t('common.english')}
          {lang === 'en' && <Check className="ml-auto size-4" />}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => setLang('zh-CN' as Lang)}>
          {t('common.chinese')}
          {lang === 'zh-CN' && <Check className="ml-auto size-4" />}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function ThemeMenu({ onDark = false }: { onDark?: boolean }) {
  const { theme, setTheme, resolved } = useTheme()
  const { t } = useI18n()
  const Icon = theme === 'system' ? Monitor : theme === 'dark' ? Moon : Sun
  const options: { value: Theme; label: string; icon: typeof Sun }[] = [
    { value: 'light', label: t('common.light'), icon: Sun },
    { value: 'dark', label: t('common.dark'), icon: Moon },
    { value: 'system', label: t('common.system'), icon: Monitor },
  ]
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className={cn('h-9 w-9', onDark ? 'text-sidebar-muted hover:bg-sidebar-accent hover:text-sidebar-foreground' : 'text-muted-foreground hover:text-foreground')}
          aria-label={`${t('common.theme')} (${resolved})`}
          title={t('common.theme')}
        >
          <Icon className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top">
        <DropdownMenuLabel>{t('common.theme')}</DropdownMenuLabel>
        <DropdownMenuSeparator />
        {options.map((o) => (
          <DropdownMenuItem key={o.value} onSelect={() => setTheme(o.value)}>
            <o.icon className="size-4" />
            {o.label}
            {theme === o.value && <Check className="ml-auto size-4" />}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function PaletteBadge() {
  return (
    <span className="inline-flex items-center gap-1 text-[11px] font-medium text-sidebar-muted">
      <Palette className="size-3" />
    </span>
  )
}
