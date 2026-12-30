import * as React from 'react'
import { en } from './en'
import { zhCN } from './zh-CN'

export type Lang = 'en' | 'zh-CN'

const dictionaries: Record<Lang, Record<string, string>> = { en, 'zh-CN': zhCN }

function detectLang(): Lang {
  try {
    const stored = localStorage.getItem('gitol.lang')
    if (stored === 'en' || stored === 'zh-CN') return stored
  } catch {
    // ignore
  }
  if (typeof navigator !== 'undefined' && navigator.language.toLowerCase().startsWith('zh')) return 'zh-CN'
  return 'en'
}

function interpolate(template: string, vars?: Record<string, string | number>): string {
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (_, k: string) => (k in vars ? String(vars[k]) : `{${k}}`))
}

export function translate(lang: Lang, key: string, vars?: Record<string, string | number>): string {
  const dict = dictionaries[lang] ?? en
  return interpolate(dict[key] ?? en[key] ?? key, vars)
}

interface I18nContextValue {
  lang: Lang
  setLang: (lang: Lang) => void
  t: (key: string, vars?: Record<string, string | number>) => string
}

const I18nContext = React.createContext<I18nContextValue | null>(null)

export function I18nProvider({ children }: { children: React.ReactNode }) {
  const [lang, setLangState] = React.useState<Lang>(detectLang)
  React.useEffect(() => {
    document.documentElement.lang = lang === 'zh-CN' ? 'zh-CN' : 'en'
    try {
      localStorage.setItem('gitol.lang', lang)
    } catch {
      // ignore
    }
  }, [lang])
  const value = React.useMemo<I18nContextValue>(
    () => ({
      lang,
      setLang: setLangState,
      t: (key, vars) => translate(lang, key, vars),
    }),
    [lang],
  )
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n(): I18nContextValue {
  const ctx = React.useContext(I18nContext)
  if (!ctx) throw new Error('useI18n must be used inside I18nProvider')
  return ctx
}

export function useErrorMessage() {
  const { lang, t } = useI18n()
  return React.useCallback(
    (err: unknown): string => {
      if (err && typeof err === 'object' && 'code' in err) {
        const code = String((err as { code?: unknown }).code ?? '')
        const key = `errors.${code}`
        const dict = dictionaries[lang] ?? en
        if (key in dict) return t(key)
        if (key in en) return t(key)
        if ('message' in err && typeof (err as { message?: unknown }).message === 'string') return String((err as { message: string }).message)
      }
      if (err instanceof Error) return err.message
      return t('errors.internal_error')
    },
    [lang, t],
  )
}
