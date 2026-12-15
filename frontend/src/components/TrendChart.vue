<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Chart, Legend, LineController, LineElement, LinearScale, PointElement, Tooltip } from 'chart.js'
import { stamp } from '../report.js'

Chart.register(Legend, LineController, LineElement, LinearScale, PointElement, Tooltip)
const props = defineProps({ points: Array, baseline: Object, finding: Object, unit: String })
const emit = defineEmits(['select'])
const target = ref(null)
let chart

onMounted(() => {
  const { points, baseline, finding } = props
  const samples = []
  for (const [i, point] of points.entries()) {
    if (i && point.start - points[i - 1].end > 86400) samples.push({ x: point.start, y: null })
    samples.push({ x: point.start, y: point.value, id: point.id, abnormal: i >= finding.first && i <= finding.last })
  }
  const datasets = [{
    label: '任务指标', data: samples, borderColor: '#2f71ff',
    pointBackgroundColor: context => context.raw?.abnormal ? '#bd3b2b' : '#2f71ff',
    pointRadius: 4, pointHitRadius: 8, borderWidth: 2,
  }]
  for (const [label, value, color] of [
    ['历史中位数', baseline.median, '#208365'], ['判定上限', baseline.upper, '#bd632d'],
  ]) {
    if (value == null) continue
    datasets.push({ label, data: [{ x: points[0].start, y: value }, { x: points.at(-1).start, y: value }],
      borderColor: color, borderDash: [6, 4], borderWidth: 1, pointRadius: 0 })
  }
  chart = new Chart(target.value, {
    type: 'line', data: { datasets },
    options: {
      responsive: true, maintainAspectRatio: false, animation: false,
      scales: {
        x: { type: 'linear', title: { display: true, text: '任务开始时间' }, ticks: { callback: stamp, maxTicksLimit: 5 } },
        y: { beginAtZero: true, title: { display: true, text: props.unit } },
      },
      plugins: { tooltip: { callbacks: { title: items => stamp(items[0].parsed.x) } } },
      onClick: (_event, elements) => {
        const selection = elements.find(item => item.datasetIndex === 0)
        const point = selection && samples[selection.index]
        if (point?.id != null) emit('select', point.id)
      },
    },
  })
})
onBeforeUnmount(() => chart?.destroy())
</script>

<template><div class="chart"><canvas ref="target" role="img" aria-label="任务指标和历史基线趋势图" /></div></template>
