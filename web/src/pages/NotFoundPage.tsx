import { Link } from 'react-router-dom'
import { Compass, Home } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n'

export function NotFoundPage() {
  const { t } = useI18n()
  return (
    <div className="mx-auto flex min-h-[60vh] max-w-lg flex-col items-center justify-center px-4 text-center">
      <span className="grid size-14 place-items-center rounded-2xl border border-primary/20 bg-primary/10 text-primary">
        <Compass className="size-6" />
      </span>
      <p className="mt-6 font-display text-5xl font-bold tracking-tight">404</p>
      <h1 className="mt-2 font-display text-xl font-semibold">{t('notFound.title')}</h1>
      <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{t('notFound.body')}</p>
      <Button asChild className="mt-6">
        <Link to="/">
          <Home className="size-4" />
          {t('common.backToRepos')}
        </Link>
      </Button>
    </div>
  )
}
