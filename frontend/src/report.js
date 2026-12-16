const number = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 3 });
const time = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
  second: '2-digit', hourCycle: 'h23',
});
const date = new Intl.DateTimeFormat('sv-SE', { year: 'numeric', month: '2-digit', day: '2-digit' });
export const fmt = value => value == null ? '—' : number.format(value);
export const stamp = value => time.format(new Date(value * 1000));
export const route = group => group.startId + ' → ' + group.finishId;
export const signed = value => (value > 0 ? '+' : '') + fmt(value);
export const measure = (value, unit) => value == null ? '—' : fmt(value) + ' ' + unit;

export function defaultScope() {
  const end = new Date();
  const start = new Date(end);
  start.setDate(start.getDate() - 6);
  return { from: date.format(start), to: date.format(end), history: '7', replay: '0' };
}

export function reportEntries(report) {
  return (report?.series ?? []).flatMap((series, index) => {
    const findings = series.findings.length ? series.findings : [{
      type: series.baseline.upper == null ? '历史基线不足' : '未触发异常',
      action: '继续观察',
      algorithm: series.algorithm,
      peak: series.points.findLastIndex(p => p.start >= report.from && p.start < report.to && p.value != null),
    }];
    return findings.filter(f => f.peak >= 0).map(finding => ({
      id: [index, finding.algorithm ?? '', finding.peak].join(':'), series, finding, point: series.points[finding.peak],
    }));
  }).sort((a, b) => Number(b.finding.first != null) - Number(a.finding.first != null)
    || b.point.start - a.point.start);
}
