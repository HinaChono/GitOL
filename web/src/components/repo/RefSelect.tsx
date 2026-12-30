import { useQuery } from '@tanstack/react-query'
import { GitBranch, Tag } from 'lucide-react'
import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectSeparator, SelectTrigger, SelectValue } from '@/components/ui/select'
import { getBranches, getTags, type RepoKey } from '@/api/repos'
import { useI18n } from '@/i18n'

interface RefSelectProps {
  repoKey: RepoKey
  value: string
  onChange: (ref: string) => void
  className?: string
  id?: string
}

export function RefSelect({ repoKey, value, onChange, className, id }: RefSelectProps) {
  const { t } = useI18n()
  const branchesQuery = useQuery({ queryKey: ['branches', repoKey.owner, repoKey.repo], queryFn: () => getBranches(repoKey) })
  const tagsQuery = useQuery({ queryKey: ['tags', repoKey.owner, repoKey.repo], queryFn: () => getTags(repoKey) })
  const branches = branchesQuery.data?.items ?? []
  const tags = tagsQuery.data?.items ?? []
  // A branch and a tag may share the same short name. Short refs resolve to
  // branches first, so only colliding tags/branches use their full ref name.
  const branchNames = new Set(branches.map((b) => b.name))
  const tagNames = new Set(tags.map((tag) => tag.name))
  const branchValue = (b: { name: string; ref: string }) => (tagNames.has(b.name) ? b.ref : b.name)
  const tagValue = (tag: { name: string; ref: string }) => (branchNames.has(tag.name) ? tag.ref : tag.name)
  const normalizeValue = (v: string) => {
    if (v.startsWith('refs/')) return v
    if (branchNames.has(v)) return tagNames.has(v) ? `refs/heads/${v}` : v
    if (tagNames.has(v)) return `refs/tags/${v}`
    return v
  }
  const displayValue = value.startsWith('refs/tags/')
    ? value.slice('refs/tags/'.length)
    : value.startsWith('refs/heads/')
      ? value.slice('refs/heads/'.length)
      : value
  return (
    <Select value={normalizeValue(value)} onValueChange={onChange}>
      <SelectTrigger id={id} className={className} aria-label={t('repo.branchSelector')}>
        <GitBranch className="size-4 shrink-0 text-muted-foreground" />
        <SelectValue placeholder={value}>{displayValue}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          <SelectLabel>{t('repo.tabBranches')}</SelectLabel>
          {branches.map((b) => (
            <SelectItem key={b.ref} value={branchValue(b)}>
              <span className="font-mono text-[13px]">{b.name}</span>
              {b.is_default && <span className="ml-2 text-[11px] text-muted-foreground">{t('branches.default')}</span>}
            </SelectItem>
          ))}
        </SelectGroup>
        {tags.length > 0 && (
          <>
            <SelectSeparator />
            <SelectGroup>
              <SelectLabel>{t('repo.tabTags')}</SelectLabel>
              {tags.map((tag) => (
                <SelectItem key={tag.ref} value={tagValue(tag)}>
                  <span className="inline-flex items-center gap-1.5 font-mono text-[13px]">
                    <Tag className="size-3 opacity-70" />
                    {tag.name}
                  </span>
                </SelectItem>
              ))}
            </SelectGroup>
          </>
        )}
      </SelectContent>
    </Select>
  )
}
