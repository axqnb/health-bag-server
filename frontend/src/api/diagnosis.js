import { request } from './request.js'

export async function getReport(scope, signal) {
  const start = new Date(scope.from + 'T00:00:00')
  const end = new Date(scope.to + 'T00:00:00')
  end.setDate(end.getDate() + 1)
  if (!(start < end)) throw new Error('结束日期必须在起始日期当天或之后。')
  const report = await request('/diagnosis', {
    params: { from: start.toISOString(), to: end.toISOString(), history: scope.history },
    signal,
  })
  if (!Array.isArray(report.series)) throw new Error('诊断 API 返回了无效的数据。')
  return report
}
