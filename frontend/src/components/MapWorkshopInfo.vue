<script setup lang="ts">
  import { computed, ref, watch } from 'vue';
  import MapGalleryImage from './MapGalleryImage.vue';
  import WorkshopLightbox from './WorkshopLightbox.vue';
  import { ExpandAltOutlined } from '@ant-design/icons-vue';
  import { api, type MapWorkshopMeta, type WorkshopGallery } from '../services/api';
  import { displayAuthor, getWorkshopPreviewURL } from '../utils/mapWorkshop';

  const props = withDefaults(defineProps<{
    name: string;
    title?: string;
    workshop?: MapWorkshopMeta | null;
    previewFailed?: boolean;
    localCoverVersion?: string;
    loading?: boolean;
    disabled?: boolean;
    detailed?: boolean;
    size?: string;
  }>(), { title: '' });
  const emit = defineEmits<{ details: []; imageError: [url: string] }>();
  const gallery = ref<WorkshopGallery | null>(null);
  const selected = ref(-1);
  const enlarged = ref(false);
  const id = computed(() => props.workshop?.workshop_id || '');
  const version = computed(() => gallery.value?.updated_at || props.workshop?.time_updated || props.workshop?.downloaded_at || props.localCoverVersion || '');
  const screenshots = computed(() => (gallery.value?.previews || []).flatMap((p, i) =>
    p.type === 'image' && (p.url || p.thumb) ? [i] : []));
  watch(() => [props.name, id.value, props.detailed], async (_, __, cleanup) => {
    gallery.value = null;
    selected.value = -1;
    enlarged.value = false;
    if (!props.detailed || !id.value) return;
    const controller = new AbortController();
    cleanup(() => controller.abort());
    try {
      const data = await api.workshopGallery(props.name, id.value, controller.signal);
      if (!controller.signal.aborted) gallery.value = data;
    } catch (error) {
      if (!controller.signal.aborted) console.warn('工坊图库暂不可用，保留本地资料', error);
    }
  }, { immediate: true });
  const displayTitle = computed(() => gallery.value?.title || props.workshop?.title?.trim() || props.title || props.name);
  const previewURL = computed(() => getWorkshopPreviewURL(props.workshop));
  const filmstrip = ref<HTMLElement>();
  const pictures = computed(() => [-1, ...screenshots.value]);
  const original = async (index: number, signal: AbortSignal) => {
    const image = await api.workshopImage(props.name, id.value, index, false, version.value, signal);
    return image ?? (index === -1 ? previewURL.value : '');
  };
  watch(selected, () => filmstrip.value?.querySelector('[aria-pressed=true]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }), { flush: 'post' });
  // Render cleaned Workshop descriptions as text without interpreting HTML.
  const description = computed(() => String(gallery.value?.description || props.workshop?.description || '')
    .replace(/\[url=([^\]]+)]([^[]+)\[\/url]/gi, '$2 ($1)')
    .replace(/\[img][\s\S]*?\[\/img]/gi, '')
    .replace(/\[\*]/g, '• ')
    .replace(/\[\/?.+?]/g, '')
    .replace(/\r/g, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim());
  const formatDate = (value?: string) => {
    if (!value) return '-';
    const date = /^\d+$/.test(value) ? new Date(Number(value) * 1000) : new Date(value);
    if (Number.isNaN(date.valueOf())) return '-';
    return new Intl.DateTimeFormat('zh-CN', {
      year: 'numeric', month: '2-digit', day: '2-digit', hour:'2-digit', minute:'2-digit', timeZone:'Asia/Shanghai', hour12:false,
    }).format(date);
  };
</script>

<template>
  <button v-if="!detailed" class="map-main" type="button" :disabled="disabled"
    :aria-label="`查看 ${displayTitle} 详情`" @click="emit('details')">
    <span class="map-preview">
      <MapGalleryImage v-if="id || localCoverVersion" :name="name" :id="id" :local-cover="!!localCoverVersion" :version="version" :fallback="previewURL" />
      <span v-else>VPK</span>
    </span>
    <span class="map-copy">
      <strong :title="displayTitle">{{ displayTitle }}</strong>
      <span v-if="loading">读取中...</span>
      <span v-else class="map-byline">
        <span v-if="workshop?.author" :title="`作者：${displayAuthor(workshop.author)}`">{{ displayAuthor(workshop.author) }}</span>
        <span v-if="name !== displayTitle" class="map-filename" :title="name">{{ name }}</span>
      </span>
    </span>
  </button>
  <div v-else class="workshop-detail">
    <section class="detail-summary">
      <div v-if="id || localCoverVersion">
        <button class="detail-preview" type="button" aria-label="放大图片" @click="enlarged = true">
          <MapGalleryImage :name="name" :id="id" :local-cover="!!localCoverVersion" :index="selected" :version="version" :fallback="selected < 0 ? previewURL : ''" />
          <ExpandAltOutlined />
        </button>
        <div v-if="screenshots.length" ref="filmstrip" class="filmstrip">
          <button v-for="i in pictures" :key="i" type="button" :aria-pressed="selected === i"
            :aria-label="i < 0 ? '查看封面' : `查看截图 ${i+1}`" @click="selected = i">
            <MapGalleryImage :name="name" :id="id" :index="i" :version="version" :fallback="i < 0 ? previewURL : ''" />
          </button>
        </div>
        <WorkshopLightbox v-if="enlarged" v-model:selected="selected" :pictures="pictures" :title="displayTitle"
          :source="original" @close="enlarged = false" />
      </div>
      <div class="detail-overview">
        <div class="detail-stats">
          <div><span>文件大小</span><strong>{{ size || '-' }}</strong></div>
          <div v-if="gallery"><span>订阅人数</span><strong>{{ gallery.subscriptions?.toLocaleString() ?? '-' }}</strong></div>
          <div v-if="gallery"><span>收藏人数</span><strong>{{ gallery.favorited?.toLocaleString() ?? '-' }}</strong></div>
          <div v-if="workshop"><span>工坊更新时间</span><strong>{{ formatDate(gallery?.updated_at || workshop.time_updated).split(' ')[0] }}</strong></div>
        </div>
      </div>
    </section>
    <section v-if="description" class="description-section">
      <h3>工坊简介</h3><div>{{ description }}</div>
    </section>
    <a-descriptions :column="1" size="small" class="detail-metadata">
      <a-descriptions-item label="VPK 文件">{{ name }}</a-descriptions-item>
      <template v-if="workshop">
        <a-descriptions-item label="Workshop ID">{{ workshop.workshop_id }}</a-descriptions-item>
        <a-descriptions-item label="下载时间">{{ formatDate(workshop.downloaded_at) }}</a-descriptions-item>
        <a-descriptions-item label="工坊更新时间">{{ formatDate(gallery?.updated_at || workshop.time_updated) }}</a-descriptions-item>
      </template>
    </a-descriptions>
  </div>
</template>

<style scoped>
  .map-main {
    min-width: 0; width: 100%; padding: 0; border: 0;
    display: flex; align-items: center; gap: 12px;
    background: transparent; color: inherit; text-align: left; cursor: pointer;
  }
  .map-main:disabled { cursor: default; }
  .map-main:focus-visible { outline: 2px solid #1677ff; outline-offset: 4px; border-radius: 5px; }
  .map-preview {
    width: var(--map-cover-width, 64px); height: var(--map-cover-height, 44px); flex: 0 0 var(--map-cover-width, 64px); overflow: hidden;
    border: 1px solid rgba(148, 163, 184, .28); border-radius: 5px;
    display: grid; place-items: center; background: rgba(148, 163, 184, .1);
    color: #d97706; font-size: 10px; font-weight: 700;
  }
  .map-preview img { width: 100%; height: 100%; object-fit: cover; }
  .map-copy { min-width: 0; flex: 1 1 auto; overflow: hidden; }
  .map-copy strong {
    display: -webkit-box;
    overflow: hidden;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    overflow-wrap: anywhere;
    font-size: var(--map-title-size, 14px);
    line-height: 1.4;
  }
  .map-copy > span { color: var(--ant-color-text-secondary, #6b7280); font-size: var(--map-row-text-size, 12px); }
  :global(.dark .map-catalog-table .map-copy > span) { color: #94a3b8; }
  .map-byline { display: flex; gap: 8px; margin-top: 3px; }
  .map-byline > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .map-byline > span:not(.map-filename) { flex: 0 0 auto; max-width: 68%; }
  .map-byline > span:only-child { max-width: 100%; }
  .map-byline > span + .map-filename { opacity: .8; }
  .detail-summary { display:grid;grid-template-columns:minmax(0,1fr);gap:16px; }
  .filmstrip {display:flex;overflow-x:auto;gap:8px;margin-top:8px;padding-bottom:4px;scrollbar-width:thin}
  .filmstrip button {border:2px solid transparent;padding:0;flex:0 0 68px;height:44px;overflow:hidden;border-radius:5px;cursor:pointer}
  .filmstrip button[aria-pressed=true] {border-color:#1677ff}
  .detail-preview {--gallery-fit:contain;padding:0;cursor:zoom-in;position:relative}
  .detail-preview > .anticon { position:absolute;right:10px;bottom:10px;color:white;padding:7px;background:#141821ac;border-radius:5px;pointer-events:none; }
  .detail-preview {
    width: 100%; aspect-ratio: 16 / 9; overflow: hidden;
    border: 1px solid rgba(148, 163, 184, .28); border-radius: 7px;
    display: grid; place-items: center; background: #111820;
    color: #d97706; font-size: 18px; font-weight: 700;
  }
  .detail-preview img { width: 100%; height: 100%; object-fit: contain; }
  .detail-overview { min-width: 0; display: flex; flex-direction: column; align-items: flex-start; gap: 12px; }
  .detail-stats { width: 100%; display: grid; grid-template-columns: repeat(auto-fit,minmax(108px, 1fr)); gap: 12px; font-variant-numeric: tabular-nums; }
  .detail-stats strong { font-size: 15px; }
  .detail-stats span, .detail-stats strong { display: block; }
  .detail-stats span { margin-bottom: 4px; color: var(--ant-color-text-secondary, #6b7280); font-size: var(--map-row-text-size, 12px); }
  .description-section { margin-top: 18px; padding-top: 16px; border-top: 1px solid rgba(148, 163, 184, .24); }
  .description-section h3 { margin: 0 0 10px; font-size: 14px; }
  .description-section div { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.7; }
  @media (max-width: 520px) { .detail-stats { grid-template-columns: repeat(2, minmax(0,1fr)); } }
  .detail-metadata { margin-top: 18px; overflow-wrap: anywhere; }
  @media (max-width: 640px) {
    .detail-summary { grid-template-columns: 1fr; }
    .map-main { gap: 8px; }
    .map-preview { width: 56px; height: 38px; flex-basis: 56px; }
  }
</style>
