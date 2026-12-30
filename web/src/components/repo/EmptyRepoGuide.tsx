import { BookOpen, Terminal } from 'lucide-react'
import { CodeBlock } from '@/components/repo/CodeBlock'
import { useI18n } from '@/i18n'

export function EmptyRepoGuide({ cloneUrl, defaultBranch }: { cloneUrl: string; defaultBranch: string }) {
  const { t } = useI18n()
  const newRepoCmd = `echo "# ${t('common.appName')} repository" >> README.md
git init
git add README.md
git commit -m "first commit"
git branch -M ${defaultBranch}
git remote add origin ${cloneUrl}
git push -u origin ${defaultBranch}`
  const existingCmd = `git remote add origin ${cloneUrl}
git push -u origin ${defaultBranch}`
  return (
    <div className="rounded-2xl border border-border bg-card p-5 shadow-card sm:p-7">
      <div className="flex items-start gap-3.5">
        <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-primary/20 bg-primary/10 text-primary">
          <Terminal className="size-5" />
        </span>
        <div className="min-w-0">
          <h2 className="font-display text-xl font-semibold tracking-tight">{t('repo.emptyTitle')}</h2>
          <p className="mt-1 text-sm leading-relaxed text-muted-foreground">{t('repo.emptyBody')}</p>
        </div>
      </div>
      <div className="mt-6 grid gap-6 xl:grid-cols-2">
        <div className="min-w-0">
          <h3 className="mb-2 flex items-center gap-2 text-sm font-semibold">
            <BookOpen className="size-4 text-muted-foreground" />
            {t('repo.emptyStep1')}
          </h3>
          <CodeBlock code={newRepoCmd} language="bash" showLineNumbers={false} maxHeightClass="max-h-none" />
        </div>
        <div className="min-w-0">
          <h3 className="mb-2 flex items-center gap-2 text-sm font-semibold">
            <Terminal className="size-4 text-muted-foreground" />
            {t('repo.emptyStep2')}
          </h3>
          <CodeBlock code={existingCmd} language="bash" showLineNumbers={false} maxHeightClass="max-h-none" />
        </div>
      </div>
    </div>
  )
}
