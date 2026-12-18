<script setup>
import { computed, nextTick, ref } from 'vue'
import { ArrowLeft } from 'lucide-vue-next'
import TrendChart from '../components/TrendChart.vue'
import { fmt, measure, route, signed, stamp } from '../report.js'

const props = defineProps({ entry: Object, report: Object })
defineEmits(['back'])
const { series, finding, point } = props.entry
const { group, metric, baseline, points } = series
const delta = baseline.median == null ? null : point.value - baseline.median
const segment = finding.first == null ? [] : points.slice(finding.first, finding.last + 1)
const selected = ref(point.id)
const task = computed(() => points.find(p => p.id === selected.value))
const facts = [
  ['当前值', measure(point.value, metric.unit)],
  ['历史中位数', measure(baseline.median, metric.unit)],
  ['变化幅度', delta == null ? '—' : signed(delta) + ' ' + metric.unit + (Math.abs(baseline.median) > 1e-6 ? '（' + signed(100 * delta / baseline.median) + '%）' : '')],
  ['历史 MAD / P95', fmt(baseline.mad) + ' / ' + fmt(baseline.p95)],
  ['判定上限', measure(baseline.upper, metric.unit)],
  [series.algorithm ? '校准样本' : '历史样本', baseline.count + ' 次任务 · ' + baseline.days + ' 个采样日'],
]
if (finding.score != null && !series.algorithm) {
  facts.push(['检测分数 / 阈值', fmt(finding.score) + ' / ' + fmt(finding.limit)])
}
if (series.evaluation) {
  facts.push(
    ['评估期中位数', measure(series.evaluation.median, metric.unit)],
    ['评估期 P95', measure(series.evaluation.p95, metric.unit)],
    ['评估期有效任务', series.evaluation.count + ' 次任务'],
  )
}
if (series.pointComparison) {
  facts.push(
    ['同点位参与车辆', series.pointComparison.vehicles + ' 辆'],
    ['各车中位数的中位数', measure(series.pointComparison.median, metric.unit)],
    ['各车中位数的四分位距', measure(series.pointComparison.iqr, metric.unit)],
  )
}
async function openTask(id) {
  selected.value = id
  await nextTick()
  document.getElementById('selected-task')?.focus()
}
</script>

<template>
  <button class="text-button back" type="button" @click="$emit('back')"><ArrowLeft :size="16" />返回诊断列表</button>
  <div class="page-title"><h1>{{ metric.name }}</h1><span>{{ finding.algorithm ? finding.algorithm + ' · ' : '' }}{{ finding.type }}</span></div>
  <p class="metadata">车辆 {{ group.robotId }} · {{ route(group) }}<template v-if="group.subject"> · {{ group.subject }}</template> · 地图 {{ group.map || '未知' }} · 载荷 {{ group.load || '未知' }} · 分析版本 {{ group.version }}</p>
  <p v-if="metric.category === '到点精度'" class="metadata">到点上报值可能包含自学习补偿量，实测精度需要现场复核。</p>
  <dl class="overview detail-facts"><div v-for="[label, value] in facts" :key="label"><dt>{{ label }}</dt><dd>{{ value }}</dd></div></dl>
  <section class="panel detail-panel">
    <div class="section-title"><h2>任务趋势</h2><span>历史窗口 {{ stamp(report.historyFrom) }} 至 {{ stamp(report.from) }}（截止不含）</span></div>
    <TrendChart :points="points" :baseline="baseline" :finding="finding" :unit="metric.unit" @select="openTask" />
  </section>
  <section class="panel detail-panel">
    <div class="section-title"><h2>排查与处置</h2><strong>{{ finding.action }}</strong></div>
    <p>{{ finding.reason || (baseline.upper == null ? '补充同路径、同工况的跨天任务，核对地图、载荷和样本覆盖率。' : '继续观察同工况下的指标变化。') }}</p>
    <p v-if="segment.length">{{ stamp(segment[0].start) }} 至 {{ stamp(segment.at(-1).end) }} · {{ segment.length }} 个{{ finding.algorithm ? '标记' : '异常' }}任务 · 首末任务跨度 {{ fmt(segment.at(-1).end - segment[0].start) }} 秒 · 累计运行 {{ fmt(segment.reduce((sum,p) => sum + p.end - p.start, 0)) }} 秒</p>
  </section>
  <section class="panel detail-panel">
    <div class="section-title"><h2>关联任务</h2><span>{{ points.length }} 个任务</span></div>
    <div id="selected-task" class="task-current" tabindex="-1">
      <strong>任务 #{{ task.id }}</strong> <code>{{ task.key }}</code>
    </div>
    <div class="table-scroll task-scroll">
      <table><thead><tr><th>任务 ID</th><th>开始时间</th><th>结束时间</th><th>指标值</th><th>{{ series.algorithm ? '有效特征数' : '样本数' }}</th><th v-if="!series.algorithm">配对率</th><th>数据状态</th></tr></thead>
        <tbody><tr v-for="(item, index) in points" :key="item.id" :class="{ highlight: item.id === selected }">
          <td><button class="text-button" type="button" @click="openTask(item.id)">#{{ item.id }}</button></td>
          <td>{{ stamp(item.start) }}</td><td>{{ stamp(item.end) }}</td><td>{{ measure(item.value, metric.unit) }}</td>
          <td>{{ item.samples }}</td><td v-if="!series.algorithm">{{ item.coverage == null ? '—' : fmt(item.coverage * 100) + '%' }}</td>
          <td>{{ finding.first != null && index >= finding.first && index <= finding.last ? (finding.algorithm ? '标记' : '异常') : item.start < report.from ? '历史' : '评估' }} · {{ item.status || '缺失' }}{{ item.value == null && !series.algorithm ? ' · 未入分析' : '' }}</td>
        </tr></tbody>
      </table>
    </div>
  </section>
</template>
