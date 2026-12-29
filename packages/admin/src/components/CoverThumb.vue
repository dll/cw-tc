<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { fetchCourseCoverPreview } from '@/api/client'
import { classifyCover } from '@/composables/useCourseCover'

const props = defineProps<{
  code: string
  status: string
  coverUrl: string | null
}>()

const blobSrc = ref<string | null>(null)
let objectUrl: string | null = null

const kind = computed(() => classifyCover(props.status, props.coverUrl))

async function loadPreview() {
  if (objectUrl) {
    URL.revokeObjectURL(objectUrl)
    objectUrl = null
  }
  blobSrc.value = null
  if (kind.value !== 'preview') return
  try {
    const blob = await fetchCourseCoverPreview(props.code)
    objectUrl = URL.createObjectURL(blob)
    blobSrc.value = objectUrl
  } catch {
    // 无权限或读取失败时保持占位，不抛错、不回退为公开访问。
  }
}

watch(() => [props.code, props.status, props.coverUrl], loadPreview, { immediate: true })
onBeforeUnmount(() => {
  if (objectUrl) URL.revokeObjectURL(objectUrl)
})

const src = computed(() => (kind.value === 'public' ? props.coverUrl : blobSrc.value))
</script>

<template>
  <img v-if="src" :src="src" alt="课程封面" style="width:72px;height:48px;object-fit:cover" />
  <span v-else>{{ kind === 'none' ? '暂无封面' : '封面预览' }}</span>
</template>
