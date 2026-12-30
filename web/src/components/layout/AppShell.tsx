import * as React from 'react'
import { Link, NavLink, Outlet, useNavigate } from 'react-router-dom'
import { Database, FolderGit2, KeyRound, LogOut, Menu, Activity, LockKeyhole, Plus } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { BrandLockup, BrandMark } from '@/components/layout/Brand'
import { LanguageMenu, ThemeMenu } from '@/components/layout/Preferences'
import { ChangePasswordDialog } from '@/components/account/ChangePasswordDialog'
import { useAuth } from '@/auth/AuthProvider'
import { useI18n } from '@/i18n'
import { cn } from '@/lib/utils'

const navItems = [
  { to: '/', end: true, key: 'nav.repositories', icon: FolderGit2 },
  { to: '/storages', end: false, key: 'nav.storages', icon: Database },
  { to: '/tokens', end: false, key: 'nav.tokens', icon: KeyRound },
  { to: '/system', end: false, key: 'nav.system', icon: Activity },
] as const

function NavItems({ onNavigate, mobile = false }: { onNavigate?: () => void; mobile?: boolean }) {
  const { t } = useI18n()
  if (mobile) {
    return (
      <nav className="flex flex-col gap-1" aria-label={t('common.menu')}>
        {navItems.map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            end={item.end}
            onClick={onNavigate}
            className={({ isActive }) =>
              cn(
                'flex min-h-[44px] items-center gap-3 rounded-full px-4 text-sm font-medium transition-colors',
                isActive ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-muted hover:text-foreground',
              )
            }
          >
            <item.icon className="size-[18px] shrink-0" />
            {t(item.key)}
          </NavLink>
        ))}
      </nav>
    )
  }
  return (
    <nav className="hidden items-center gap-1 rounded-full border border-border/80 bg-muted/50 p-1 md:flex" aria-label={t('common.menu')}>
      {navItems.map((item) => (
        <NavLink
          key={item.to}
          to={item.to}
          end={item.end}
          className={({ isActive }) =>
            cn(
              'inline-flex h-8 items-center gap-2 rounded-full px-3.5 text-[13px] font-medium transition-all',
              isActive ? 'bg-background text-foreground shadow-sm ring-1 ring-border/60' : 'text-muted-foreground hover:text-foreground',
            )
          }
        >
          {({ isActive }) => (
            <>
              <item.icon className="size-3.5 shrink-0" />
              <span>{t(item.key)}</span>
              {isActive && <span className="sr-only">(current)</span>}
            </>
          )}
        </NavLink>
      ))}
    </nav>
  )
}

function AccountMenu({ onChangePassword, onNavigate }: { onChangePassword: () => void; onNavigate?: () => void }) {
  const { t } = useI18n()
  const { logout } = useAuth()
  const navigate = useNavigate()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button className="flex size-9 items-center justify-center rounded-full border border-border bg-background text-foreground transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-label={t('common.account')}>
          <span className="font-display text-xs font-bold">A</span>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel>admin · {t('common.admin')}</DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={onChangePassword}>
          <LockKeyhole className="size-4" />
          {t('common.changePassword')}
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={async () => {
            onNavigate?.()
            await logout()
            navigate('/login', { replace: true })
          }}
        >
          <LogOut className="size-4" />
          {t('common.logout')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function AppShell() {
  const { t } = useI18n()
  const [sheetOpen, setSheetOpen] = React.useState(false)
  const [passwordOpen, setPasswordOpen] = React.useState(false)

  return (
    <TooltipProvider delayDuration={250}>
      <div className="flex min-h-dvh flex-col bg-background">
        <header className="sticky top-0 z-40 border-b border-border/80 bg-background/85 backdrop-blur-md">
          <div className="mx-auto flex h-16 w-full max-w-[1280px] items-center justify-between gap-4 px-4 sm:px-6 lg:px-8">
            <div className="flex min-w-0 items-center gap-2">
              <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
                <SheetTrigger asChild>
                  <Button variant="ghost" size="icon" className="md:hidden" aria-label={t('common.openMenu')}>
                    <Menu className="size-5" />
                  </Button>
                </SheetTrigger>
                <SheetContent side="left" className="flex w-[86vw] max-w-[310px] flex-col p-0">
                  <SheetTitle className="sr-only">{t('common.menu')}</SheetTitle>
                  <div className="px-5 pb-5 pt-6">
                    <BrandLockup />
                  </div>
                  <div className="px-3">
                    <NavItems onNavigate={() => setSheetOpen(false)} mobile />
                  </div>
                  <div className="mt-auto space-y-3 border-t border-border px-5 py-4">
                    <div className="flex items-center justify-between">
                      <span className="text-xs text-muted-foreground">v2</span>
                      <div className="flex items-center gap-1">
                        <LanguageMenu />
                        <ThemeMenu />
                      </div>
                    </div>
                    <AccountMenu onChangePassword={() => { setSheetOpen(false); setPasswordOpen(true) }} onNavigate={() => setSheetOpen(false)} />
                  </div>
                </SheetContent>
              </Sheet>
              <Link to="/" className="inline-flex rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                <BrandLockup />
              </Link>
            </div>

            <NavItems />

            <div className="flex items-center gap-1.5">
              <Button asChild size="sm" className="hidden lg:inline-flex">
                <Link to="/repos/new">
                  <Plus className="size-4" />
                  {t('dashboard.newRepo')}
                </Link>
              </Button>
              <LanguageMenu />
              <ThemeMenu />
              <Tooltip>
                <TooltipTrigger asChild>
                  <div>
                    <AccountMenu onChangePassword={() => setPasswordOpen(true)} />
                  </div>
                </TooltipTrigger>
                <TooltipContent>{t('common.account')}</TooltipContent>
              </Tooltip>
            </div>
          </div>
        </header>

        <main className="mx-auto w-full min-w-0 max-w-[1280px] flex-1 px-4 pb-20 pt-7 sm:px-6 lg:px-8 lg:pt-10">
          <Outlet />
        </main>
        <footer className="border-t border-border/60">
          <div className="mx-auto flex w-full max-w-[1280px] flex-col items-center justify-between gap-1 px-4 py-5 text-xs text-muted-foreground sm:flex-row sm:px-6 lg:px-8">
            <span className="inline-flex items-center gap-2"><BrandMark className="size-4" decorative /> GitOL · {t('common.tagline')}</span>
            <span className="font-mono">flat cloud index · per-file queue</span>
          </div>
        </footer>
      </div>
      <ChangePasswordDialog key={passwordOpen ? 'open' : 'closed'} open={passwordOpen} onOpenChange={setPasswordOpen} />
    </TooltipProvider>
  )
}

export { BrandMark }
