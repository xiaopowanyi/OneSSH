import { expect, test } from '@playwright/test'
import { mockApi } from './fixtures/api'

// 同一秒启动的任务只能依靠 ID 区分游标位置。
const started = 1_800_000_000
function completed(n: number) {
  return {
    job: {
      id: `job-${String(n).padStart(4, '0')}`,
      host_id: 1,
      command: `example-${n}`,
      cwd: '/',
      status: 'exited',
      exit_code: 0,
      started_at: started,
      finished_at: started + 1,
    },
    log_bytes: 0,
  }
}

for (const total of [101, 201]) {
  test(`加载 ${total} 条任务后，轮询保留分页边界并补齐新任务`, async ({ page }) => {
    await mockApi(page)
    let latest = total
    await page.route('**/api/v1/jobs', (route) =>
      route.fulfill({ json: Array.from({ length: 100 }, (_, i) => completed(latest - i)) }),
    )
    await page.route('**/api/v1/jobs/history?*', (route) => {
      const params = new URL(route.request().url()).searchParams
      expect(params.get('before_ts')).toBe(String(started))
      const before = Number(params.get('before_id')?.slice(4))
      const items = Array.from({ length: Math.min(100, before - 1) }, (_, i) => completed(before - i - 1))
      const next = before > 101 ? { started_at: started, id: items[99].job.id } : null
      return route.fulfill({ json: { items, next_before: next } })
    })

    await page.goto('/jobs')
    const rows = page.locator('#main tbody tr')
    const more = page.getByRole('button', { name: '加载更早任务' })
    for (let size = 100; size < total; size += 100) {
      await more.click()
      await expect(rows).toHaveCount(Math.min(size + 100, total))
    }
    await expect(more).toHaveCount(0)
    latest += total === 101 ? 1 : 105
    await expect(rows).toHaveCount(latest, { timeout: 15_000 })
    const commands = await rows.locator('[title^="example-"]').allTextContents()
    expect(commands).toEqual(Array.from({ length: latest }, (_, i) => `example-${latest - i}`))
  })
}
