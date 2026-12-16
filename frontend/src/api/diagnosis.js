import { request } from './request.js'

export async function getReport(scope, signal) {
  const start = new Date(scope.from + 'T00:00:00')
  const end = new Date(scope.to + 'T00:00:00')
  end.setDate(end.getDate() + 1)
  if (!(start < end)) throw new Error('结束日期必须在起始日期当天或之后。')
  const report = await request('/diagnosis', {
    params: { from: start.toISOString(), to: end.toISOString(), history: scope.history, replay: scope.replay },
    signal,
  })
  if (!Array.isArray(report.series)) throw new Error('诊断 API 返回了无效的数据。')
  return report
}

export async function getAIReport(report, filters, onlyAnomalies, signal) {
  const result = await request('/diagnosis/ai', {
    params: {
      from: new Date(report.from * 1000).toISOString(),
      to: new Date(report.to * 1000).toISOString(),
      history: (report.from - report.historyFrom) / 86400,
      replay: report.replay ? '1' : '0',
    },
    body: { ...filters, onlyAnomalies },
    signal,
  })
  if (!result.report?.summary || !Array.isArray(result.report.findings) || !Array.isArray(result.report.actions)) {
    throw new Error('AI 接口未返回可展示的报告。')
  }
  return result
}
