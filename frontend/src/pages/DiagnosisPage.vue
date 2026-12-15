<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ChevronRight, RefreshCw } from 'lucide-vue-next'
import { getReport } from '../api/diagnosis.js'
import { defaultScope, measure, reportEntries, route, signed, stamp } from '../report.js'
import PaginationBar from '../components/PaginationBar.vue'
import DiagnosisDetail from './DiagnosisDetail.vue'

const defaults = defaultScope()
const query = new URLSearchParams(location.search)
const scope = ref(Object.fromEntries(Object.entries(defaults).map(([key, value]) => [key, query.get(key) || value])))
const report = ref(null)
const error = ref('')
const loading = ref(false)
const selected = ref(null)
const filters = ref({ robot: '', path: '', action: '' })
const onlyAnomalies = ref(false)
const page = ref(1)
const pageSize = 15
let controller

const entries = computed(() => reportEntries(report.value))
const anomalyCount = computed(() => entries.value.filter(entry => entry.finding.first != null).length)
const insufficientCount = computed(() => entries.value.filter(entry => entry.series.baseline.upper == null).length)
const fields = [
  { key: 'robot', label: '车辆', value: entry => String(entry.series.group.robotId) },
  { key: 'path', label: '路径', value: entry => route(entry.series.group) },
  { key: 'action', label: '处置建议', value: entry => entry.finding.action },
]
const options = computed(() => Object.fromEntries(fields.map(field => [
  field.key, [...new Set(entries.value.map(field.value))],
])))
const filtered = computed(() => entries.value.filter(entry =>
  (!onlyAnomalies.value || entry.finding.first != null)
  && fields.every(field => !filters.value[field.key] || filters.value[field.key] === field.value(entry)),
))
const pages = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize)))
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))

async function run() {
  controller?.abort()
  const request = new AbortController()
  controller = request
  loading.value = true
  error.value = ''
  report.value = null
  filters.value = { robot: '', path: '', action: '' }
  page.value = 1
  try {
    const result = await getReport(scope.value, request.signal)
    if (request.signal.aborted) return
    report.value = result
    history.replaceState(null, '', '?' + new URLSearchParams(scope.value))
  } catch (cause) {
    if (!request.signal.aborted) error.value = cause.message
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
function open(entry) {
  selected.value = entry
  if (entry) window.scrollTo(0, 0)
}
function change(entry) {
  const median = entry.series.baseline.median
  return median == null ? '—' : signed(entry.point.value - median) + ' ' + entry.series.metric.unit
}
onMounted(run)
onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <DiagnosisDetail v-if="selected" :entry="selected" :report="report" @back="open(null)" />
  <template v-else>
    <div class="page-title"><h1>离线诊断</h1><span>{{ Intl.DateTimeFormat().resolvedOptions().timeZone }}</span></div>
    <form class="tools" @submit.prevent="run">
      <label>评估起始日<input v-model="scope.from" type="date" required /></label>
      <label>评估结束日（含）<input v-model="scope.to" type="date" :min="scope.from" required /></label>
      <label>历史窗口<select v-model="scope.history"><option value="3">3 天</option><option value="7">7 天</option><option value="14">14 天</option></select></label>
      <button type="submit" class="primary" :disabled="loading"><RefreshCw :size="15" />运行诊断</button>
    </form>
    <p v-if="loading" class="message" role="status">正在读取任务指标…</p>
    <p v-else-if="error" class="message error" role="alert">{{ error }}</p>
    <section v-else-if="report" class="panel" aria-label="诊断结果">
      <dl class="overview">
        <div><dt>结果</dt><dd>{{ entries.length }}</dd></div>
        <div><dt>异常区段</dt><dd>{{ anomalyCount }}</dd></div>
        <div><dt>历史基线不足</dt><dd>{{ insufficientCount }}</dd></div>
      </dl>
      <div class="tools table-tools">
        <div class="segments" aria-label="结果类型">
          <button type="button" :aria-pressed="!onlyAnomalies" @click="onlyAnomalies = false; page = 1">全部结果</button>
          <button type="button" :aria-pressed="onlyAnomalies" @click="onlyAnomalies = true; page = 1">仅异常</button>
        </div>
        <select v-for="field in fields" :key="field.key" v-model="filters[field.key]" :aria-label="field.label" @change="page = 1">
          <option value="">全部{{ field.label }}</option>
          <option v-for="option in options[field.key]" :key="option">{{ option }}</option>
        </select>
      </div>
      <div v-if="visible.length" class="table-scroll">
        <table>
          <thead><tr><th>车辆 / 路径</th><th>诊断指标</th><th>当前值</th><th>较基线</th><th>任务时间</th><th>判定 / 处置</th><th scope="col">详情</th></tr></thead>
          <tbody><tr v-for="entry in visible" :key="entry.id">
            <td>车辆 {{ entry.series.group.robotId }}<small>{{ route(entry.series.group) }}</small></td>
            <td><button class="text-button" type="button" @click="open(entry)">{{ entry.series.metric.name }}</button></td>
            <td class="number">{{ measure(entry.point.value, entry.series.metric.unit) }}</td>
            <td class="number">{{ change(entry) }}</td>
            <td>{{ stamp(entry.series.points[entry.finding.first ?? entry.finding.peak].start) }}<small v-if="entry.finding.last != null">至 {{ stamp(entry.series.points[entry.finding.last].end) }}</small></td>
            <td><span :class="{ warning: entry.finding.first != null }">{{ entry.finding.type }}</span><small>{{ entry.finding.action }}</small></td>
            <td><button type="button" class="icon-button" :aria-label="'查看 ' + entry.series.metric.name" title="查看详情" @click="open(entry)"><ChevronRight :size="16" /></button></td>
          </tr></tbody>
        </table>
      </div>
      <p v-else class="message">当前条件下没有{{ onlyAnomalies ? '异常区段' : '可比较的任务指标' }}。</p>
      <PaginationBar :page="page" :pages="pages" :count="filtered.length" @change="page = $event" />
    </section>
  </template>
</template>
