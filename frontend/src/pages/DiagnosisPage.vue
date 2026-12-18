<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ChevronRight, RefreshCw, Sparkles } from 'lucide-vue-next'
import { getAIReport, getReport } from '../api/diagnosis.js'
import { defaultScope, measure, reportEntries, route, signed, stamp } from '../report.js'
import PaginationBar from '../components/PaginationBar.vue'
import DiagnosisDetail from './DiagnosisDetail.vue'

const defaults = defaultScope()
const query = new URLSearchParams(location.search)
const scope = ref(Object.fromEntries(Object.entries(defaults).map(([key, value]) => [key, query.get(key) || value])))
const report = ref(null)
const error = ref('')
const loading = ref(false)
const aiResult = ref(null)
const aiLoading = ref(false)
const aiError = ref('')
const selected = ref(null)
const emptyFilters = { robot: '', path: '', category: '', action: '', algorithm: '' }
const filters = ref({ ...emptyFilters })
const onlyAnomalies = ref(false)
const page = ref(1)
const pageSize = 15
let controller
let aiController

const entries = computed(() => reportEntries(report.value))
const anomalyCount = computed(() => entries.value.filter(entry => entry.finding.first != null).length)
const insufficientCount = computed(() => entries.value.filter(entry => entry.series.baseline.upper == null).length)
const baseFields = [
  { key: 'robot', label: '车辆', value: entry => String(entry.series.group.robotId) },
  { key: 'path', label: '路径', value: entry => route(entry.series.group) },
  { key: 'category', label: '分析对象', value: entry => entry.series.metric.category || '其他' },
  { key: 'action', label: '处置建议', value: entry => entry.finding.action },
]
const fields = computed(() => report.value?.replay ? [...baseFields, {
  key: 'algorithm', label: '检测方法', value: entry => entry.finding.algorithm || '基线规则',
}] : baseFields)
const options = computed(() => Object.fromEntries(fields.value.map(field => [
  field.key, [...new Set(entries.value.map(field.value))],
])))
const filtered = computed(() => entries.value.filter(entry =>
  (!onlyAnomalies.value || entry.finding.first != null)
  && fields.value.every(field => !filters.value[field.key] || filters.value[field.key] === field.value(entry)),
))
const pages = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize)))
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))

async function run() {
  controller?.abort()
  resetAI()
  const request = new AbortController()
  controller = request
  loading.value = true
  error.value = ''
  report.value = null
  filters.value = { ...emptyFilters }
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

function resetAI() {
  aiController?.abort()
  aiController = undefined
  aiResult.value = null
  aiLoading.value = false
  aiError.value = ''
}

async function analyze() {
  const pending = new AbortController()
  aiController = pending
  aiLoading.value = true
  aiError.value = ''
  aiResult.value = null
  try {
    const result = await getAIReport(report.value, filters.value, onlyAnomalies.value, pending.signal)
    if (aiController === pending) aiResult.value = result
  } catch (cause) {
    if (aiController === pending) {
      aiError.value = cause.status === 404
        ? '当前后端未提供 AI 分析接口。请启动最新版 health-bag-server.exe 后刷新页面。'
        : cause.message
    }
  } finally {
    if (aiController === pending) {
      aiController = undefined
      aiLoading.value = false
    }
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
watch([filters, onlyAnomalies], resetAI, { deep: true, flush: 'sync' })
onMounted(run)
onBeforeUnmount(() => {
  controller?.abort()
  aiController?.abort()
})
</script>

<template>
  <DiagnosisDetail v-if="selected" :entry="selected" :report="report" @back="open(null)" />
  <template v-else>
    <div class="page-title"><h1>离线诊断</h1><span>{{ Intl.DateTimeFormat().resolvedOptions().timeZone }}</span></div>
    <form class="tools" @submit.prevent="run">
      <label>评估起始日<input v-model="scope.from" type="date" required /></label>
      <label>评估结束日（含）<input v-model="scope.to" type="date" :min="scope.from" required /></label>
      <label>历史窗口<select v-model="scope.history"><option value="3">3 天</option><option value="7">7 天</option><option value="14">14 天</option></select></label>
      <label class="replay-toggle"><input v-model="scope.replay" type="checkbox" true-value="1" false-value="0" />试验算法回放</label>
      <button type="submit" class="primary" :disabled="loading"><RefreshCw :size="15" />运行诊断</button>
    </form>
    <p v-if="loading" class="message" role="status">正在读取任务指标…</p>
    <p v-else-if="error" class="message error" role="alert">{{ error }}</p>
    <section v-else-if="report" class="panel" aria-label="诊断结果">
      <dl class="overview">
        <div><dt>结果</dt><dd>{{ entries.length }}</dd></div>
        <div><dt>{{ report.replay ? '异常结果' : '异常区段' }}</dt><dd>{{ anomalyCount }}</dd></div>
        <div><dt>历史基线不足</dt><dd>{{ insufficientCount }}</dd></div>
      </dl>
      <dl v-if="report.replay" class="overview replay-coverage" aria-label="试验算法覆盖">
        <div v-for="item in report.replay" :key="item.algorithm">
          <dt>{{ item.algorithm }}</dt><dd>已评估 {{ item.evaluated }} · 条件不足 {{ item.skipped }}</dd>
        </div>
      </dl>
      <details v-if="report.replay" class="replay-requirements">
        <summary>评估条件</summary>
        <p>EWMA 和 CUSUM 每个指标至少需要 10 个历史任务，跨 2 个采样日，评估期至少需要 5 个连续有效任务。PELT 同样需要历史基线，评估期至少需要 16 个连续有效任务。</p>
        <p>Isolation Forest 分别分析任务七项指标和扭动指标。每组至少需要 60 个所需指标齐全的历史任务，跨 2 个采样日，训练集至少有两项指标出现过变化。</p>
      </details>
      <div class="tools table-tools">
        <div class="segments" aria-label="结果类型">
          <button type="button" :aria-pressed="!onlyAnomalies" @click="onlyAnomalies = false; page = 1">全部结果</button>
          <button type="button" :aria-pressed="onlyAnomalies" @click="onlyAnomalies = true; page = 1">仅异常</button>
        </div>
        <select v-for="field in fields" :key="field.key" v-model="filters[field.key]" :aria-label="field.label" @change="page = 1">
          <option value="">全部{{ field.label }}</option>
          <option v-for="option in options[field.key]" :key="option" :value="option">{{ option }}</option>
        </select>
        <button type="button" class="ai-button" :disabled="aiLoading || !filtered.length" aria-describedby="ai-scope" @click="analyze">
          <Sparkles :size="15" />{{ aiLoading ? '分析中…' : 'AI 算法分析' }}
        </button>
      </div>
      <div class="ai-panel">
        <p id="ai-scope" class="ai-scope">将当前筛选结果的诊断摘要发送给 Claude，最多纳入 100 条结果。</p>
        <div v-if="aiLoading" class="ai-progress">
          <p role="status">正在生成报告…</p>
          <button type="button" class="text-button" @click="resetAI">取消分析</button>
        </div>
        <p v-if="aiError" class="error" role="alert">{{ aiError }}</p>
        <section v-if="aiResult" class="ai-report" aria-label="AI 分析报告" aria-live="polite">
          <div class="section-title">
            <h2>AI 分析报告</h2>
            <span>纳入 {{ aiResult.included }} / {{ aiResult.total }} 条结果</span>
          </div>
          <p>{{ aiResult.report.summary }}</p>
          <template v-if="aiResult.report.findings.length">
            <h3>主要发现</h3>
            <ul><li v-for="(item, index) in aiResult.report.findings" :key="index">{{ item }}</li></ul>
          </template>
          <template v-if="aiResult.report.actions.length">
            <h3>排查建议</h3>
            <ol><li v-for="(item, index) in aiResult.report.actions" :key="index">{{ item }}</li></ol>
          </template>
          <p class="ai-limits">{{ aiResult.report.limitations }}</p>
        </section>
      </div>
      <div v-if="visible.length" class="table-scroll">
        <table>
          <thead><tr><th>车辆 / 路径</th><th>诊断指标</th><th>当前值</th><th>较基线</th><th>任务时间</th><th>判定 / 处置</th><th scope="col">详情</th></tr></thead>
          <tbody><tr v-for="entry in visible" :key="entry.id">
            <td>车辆 {{ entry.series.group.robotId }}<small>{{ route(entry.series.group) }}</small></td>
            <td><button class="text-button" type="button" @click="open(entry)">{{ entry.series.metric.name }}</button><small v-if="entry.series.group.subject">{{ entry.series.group.subject }}</small></td>
            <td class="number">{{ measure(entry.point.value, entry.series.metric.unit) }}</td>
            <td class="number">{{ change(entry) }}</td>
            <td>{{ stamp(entry.series.points[entry.finding.first ?? entry.finding.peak].start) }}<small v-if="entry.finding.last != null">至 {{ stamp(entry.series.points[entry.finding.last].end) }}</small></td>
            <td><span :class="{ warning: entry.finding.first != null }">{{ entry.finding.algorithm ? entry.finding.algorithm + ' · ' : '' }}{{ entry.finding.type }}</span><small>{{ entry.finding.action }}</small></td>
            <td><button type="button" class="icon-button" :aria-label="'查看 ' + entry.series.metric.name" title="查看详情" @click="open(entry)"><ChevronRight :size="16" /></button></td>
          </tr></tbody>
        </table>
      </div>
      <p v-else class="message">当前条件下没有{{ onlyAnomalies ? '异常结果' : '可比较的任务指标' }}。</p>
      <PaginationBar :page="page" :pages="pages" :count="filtered.length" @change="page = $event" />
    </section>
  </template>
</template>
