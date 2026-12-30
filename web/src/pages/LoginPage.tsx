import * as React from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { ArrowRight, Eye, EyeOff, Layers, LockKeyhole, Workflow } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { BrandLockup, BrandMark } from '@/components/layout/Brand'
import { LanguageMenu, ThemeMenu } from '@/components/layout/Preferences'
import { useAuth } from '@/auth/AuthProvider'
import { useI18n, useErrorMessage } from '@/i18n'

const featureIcons = [Layers, Workflow, LockKeyhole]

export function LoginPage() {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const { status, login } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const [password, setPassword] = React.useState('')
  const [showPassword, setShowPassword] = React.useState(false)
  const [error, setError] = React.useState('')
  const [busy, setBusy] = React.useState(false)

  const fromState = (location.state as { from?: { pathname?: string; search?: string; hash?: string } } | null)?.from
  const from = `${fromState?.pathname ?? '/'}${fromState?.search ?? ''}${fromState?.hash ?? ''}`

  if (status === 'authed') return <Navigate to={from} replace />

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!password) return
    setBusy(true)
    setError('')
    try {
      await login(password)
      navigate(from, { replace: true })
    } catch (err) {
      setError(errorMessage(err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  const features = [
    { title: t('login.feature1Title'), body: t('login.feature1Body'), Icon: featureIcons[0] },
    { title: t('login.feature2Title'), body: t('login.feature2Body'), Icon: featureIcons[1] },
    { title: t('login.feature3Title'), body: t('login.feature3Body'), Icon: featureIcons[2] },
  ]

  return (
    <div className="relative flex min-h-dvh flex-col bg-background">
      <div className="pointer-events-none absolute inset-x-0 top-0 h-[520px] bg-dotgrid opacity-50 [mask-image:linear-gradient(to_bottom,black,transparent)]" aria-hidden="true" />
      <header className="relative z-10 mx-auto flex w-full max-w-[1280px] items-center justify-between px-4 py-5 sm:px-6 lg:px-8">
        <BrandLockup />
        <div className="flex items-center gap-1">
          <LanguageMenu />
          <ThemeMenu />
        </div>
      </header>

      <main className="relative z-10 mx-auto grid w-full max-w-[1280px] flex-1 items-center gap-12 px-4 py-10 sm:px-6 lg:grid-cols-[1.08fr_0.92fr] lg:gap-20 lg:px-8">
        <section className="max-w-2xl">
          <span className="inline-flex items-center gap-2 rounded-full border border-border bg-card px-3 py-1 text-xs font-medium text-muted-foreground shadow-sm">
            <span className="size-1.5 rounded-full bg-foreground" />
            {t('login.footer')}
          </span>
          <h1 className="mt-6 font-display text-[2.6rem] font-bold leading-[1.04] tracking-[-0.04em] sm:text-[3.4rem] lg:text-[4.15rem]">
            {t('login.brandTitle')}
          </h1>
          <p className="mt-6 max-w-xl text-base leading-relaxed text-muted-foreground sm:text-[17px]">{t('login.brandBody')}</p>
          <div className="mt-10 grid gap-6 sm:grid-cols-3">
            {features.map(({ title, body, Icon }) => (
              <div key={title} className="min-w-0">
                <span className="grid size-9 place-items-center rounded-full border border-border bg-card text-foreground shadow-sm">
                  <Icon className="size-4" />
                </span>
                <p className="mt-3 font-display text-sm font-semibold">{title}</p>
                <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{body}</p>
              </div>
            ))}
          </div>
          <div className="mt-12 hidden items-center gap-3 lg:flex">
            <div className="flex h-12 items-center rounded-full border border-border bg-card px-5 shadow-card">
              <span className="font-mono text-xs text-muted-foreground">git push</span>
              <ArrowRight className="mx-3 size-4 text-muted-foreground" />
              <span className="font-mono text-xs font-semibold">local cache</span>
              <ArrowRight className="mx-3 size-4 text-muted-foreground" />
              <span className="font-mono text-xs font-semibold">cloud × N</span>
            </div>
            <BrandMark className="size-12" decorative />
          </div>
        </section>

        <section className="w-full justify-self-end lg:max-w-[420px]">
          <div className="rounded-[1.75rem] border border-border bg-card p-6 shadow-card sm:p-8">
            <div className="mb-7">
              <p className="text-xs font-semibold uppercase tracking-[0.16em] text-muted-foreground">GitOL Console</p>
              <h2 className="mt-2 font-display text-3xl font-bold tracking-tight">{t('login.welcome')}</h2>
              <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{t('login.subtitle')}</p>
            </div>
            <form onSubmit={onSubmit} className="space-y-5">
              <div className="space-y-2">
                <Label htmlFor="login-password">{t('login.passwordLabel')}</Label>
                <div className="relative">
                  <Input
                    id="login-password"
                    type={showPassword ? 'text' : 'password'}
                    autoComplete="current-password"
                    autoFocus
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder={t('login.passwordPlaceholder')}
                    className="h-12 rounded-xl bg-background pr-11"
                    aria-invalid={error ? true : undefined}
                    aria-describedby={error ? 'login-error' : undefined}
                  />
                  <button
                    type="button"
                    onClick={() => setShowPassword((v) => !v)}
                    className="absolute right-1.5 top-1/2 grid size-9 -translate-y-1/2 place-items-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground"
                    aria-label={showPassword ? t('login.hidePassword') : t('login.showPassword')}
                  >
                    {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
              </div>
              {error && (
                <Alert variant="destructive" id="login-error">
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              )}
              <Button type="submit" size="lg" className="w-full" disabled={busy || !password}>
                {busy ? t('login.submitting') : t('login.submit')}
                <ArrowRight className="size-4" />
              </Button>
            </form>
            <p className="mt-6 text-center text-xs leading-relaxed text-muted-foreground">{t('common.tagline')}</p>
          </div>
        </section>
      </main>
      <footer className="relative z-10 px-6 pb-6 text-center text-xs text-muted-foreground">GitOL · {t('common.tagline')}</footer>
    </div>
  )
}
