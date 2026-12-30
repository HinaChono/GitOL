import { getJob } from '@/api/system'
import type { Job } from '@/api/types'

export async function waitForJob(id: string, opts: { intervalMs?: number; timeoutMs?: number } = {}): Promise<Job> {
  const interval = opts.intervalMs ?? 450
  const timeout = opts.timeoutMs ?? 90_000
  const deadline = Date.now() + timeout
  for (;;) {
    const job = await getJob(id)
    if (job.status === 'succeeded') return job
    if (job.status === 'failed') throw new Error(job.error || 'job failed')
    if (Date.now() > deadline) throw new Error('timed out waiting for job')
    await new Promise((r) => setTimeout(r, interval))
  }
}
