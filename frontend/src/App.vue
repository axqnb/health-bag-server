<script setup>
import { Activity, ClipboardList } from 'lucide-vue-next'
import DiagnosisPage from './pages/DiagnosisPage.vue'
</script>

<template>
  <div class="system-shell">
    <header class="topbar"><Activity :size="19" /><strong>AGV 运维平台</strong></header>
    <aside class="sidebar" aria-label="系统导航">
      <a href="." aria-current="page"><ClipboardList :size="16" />离线诊断</a>
    </aside>
    <main class="workspace"><DiagnosisPage /></main>
  </div>
</template>
