<script setup>
import { ChevronLeft, ChevronRight } from 'lucide-vue-next'
defineProps({ page: Number, pages: Number, count: Number })
defineEmits(['change'])
</script>

<template>
  <footer class="pagination">
    <span>共 {{ count }} 条</span>
    <button type="button" aria-label="上一页" title="上一页" :disabled="page <= 1" @click="$emit('change', page - 1)"><ChevronLeft :size="16" /></button>
    <span>{{ page }} / {{ pages }}</span>
    <button type="button" aria-label="下一页" title="下一页" :disabled="page >= pages" @click="$emit('change', page + 1)"><ChevronRight :size="16" /></button>
  </footer>
</template>
