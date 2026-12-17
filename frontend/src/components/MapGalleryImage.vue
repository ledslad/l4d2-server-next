<script setup lang="ts">
  import { onMounted, onBeforeUnmount, ref, watch } from 'vue';
  import { api } from '../services/api';

  const props = withDefaults(defineProps<{
    name: string; id: string; localCover?: boolean; version?: string; fallback?: string; index?: number; original?: boolean;
  }>(), { index: -1, version: '', fallback: '' });
  const host = ref<HTMLElement>();
  const visible = ref(false);
  const src = ref('');
  let observer: IntersectionObserver | undefined;
  onMounted(() => {
    observer = new IntersectionObserver(([entry]) => {
      if (!entry?.isIntersecting) return;
      visible.value = true;
      observer?.disconnect();
    }, { rootMargin: '180px' });
    observer.observe(host.value!);
  });
  onBeforeUnmount(() => observer?.disconnect());
  watch(() => [visible.value, props.name, props.id, props.index, props.version, props.localCover, props.original, props.fallback],
    async (_, __, cleanup) => {
      src.value = '';
      if (!visible.value || (!props.id && !props.localCover)) return;
      const abort = new AbortController();
      let url = '';
      cleanup(() => { abort.abort(); if (url) URL.revokeObjectURL(url); });
      try {
        const blob = await api.workshopImage(props.name, props.id, props.index, !props.original, props.version, abort.signal);
        if (abort.signal.aborted) return;
        if (blob) url = URL.createObjectURL(blob);
        src.value = url || props.fallback;
      } catch (error) {
        if (abort.signal.aborted) return;
        console.warn('工坊图库请求失败', error);
        src.value = props.fallback;
      }
    });
</script>
<template>
  <span ref="host" class="gallery-image">
    <img v-if="src" :src="src" alt="" decoding="async" referrerpolicy="no-referrer" @error="src = ''">
    <span v-else>{{ index < 0 ? 'VPK' : index + 1 }}</span>
  </span>
</template>
<style scoped>
  .gallery-image { display:grid;place-items:center;width:100%;height:100%;min-height:0;overflow:hidden; }
  img { width:100%;height:100%;min-height:0;object-fit:var(--gallery-fit,cover); }
</style>
