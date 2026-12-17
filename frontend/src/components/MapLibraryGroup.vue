<script setup lang="ts">
  import { computed } from 'vue';
  import { DownOutlined, RightOutlined } from '@ant-design/icons-vue';
  import type { MapLifecycleItem, MapPackageRelations, MapSummaryItem } from '../services/api';
  import type { useCurrentMapProgress } from '../utils/useCurrentMapProgress';
  import { formatBytes } from '../utils/format';
  import { formatMapTime } from '../utils/mapPlayProgress';
  import { getWorkshopPreviewURL } from '../utils/mapWorkshop';
  import MapWorkshopInfo from './MapWorkshopInfo.vue';
  import MapPlayRecord from './MapPlayRecord.vue';

  const props = defineProps<{
    group: [MapLifecycleItem, ...MapLifecycleItem[]];
    summaries: Record<string, MapSummaryItem>;
    packages: Record<string, MapPackageRelations>;
    loading: Record<string, boolean>;
    currentGame: ReturnType<typeof useCurrentMapProgress>['value'];
    selected: Set<string>;
    folded: boolean;
    failedPreviews: Set<string>;
    localCovers: Record<string, string>;
    canOpen: (name: string) => boolean;
    hasWarnings: (name: string) => boolean;
  }>();
  const emit = defineEmits<{
    fold: []; select: [name: string]; imageError: [url: string];
    details: [name: string, tab?: 'history'];
  }>();
  const lead = computed(() => props.group[0]);
  const multi = computed(() => props.group.length > 1);
  const summary = computed(() => props.summaries[lead.value.name]);
  const isCampaign = ({ name }: MapLifecycleItem) => !props.packages[name]?.local_dependency &&
    !!(props.packages[name]?.has_chapters || props.summaries[name]?.chapter_count);
  const campaigns = computed(() => props.group.filter(isCampaign));
  const dependencies = computed(() => props.group.length - campaigns.value.length);
  const warnings = computed(() => props.group.filter(file => file.error || props.hasWarnings(file.name)));
  const selectedCount = computed(() => props.group.filter(file => props.selected.has(file.name)).length);
  const fileSize = (file: MapLifecycleItem) => file.missing ? '未知' : file.size_label || formatBytes(file.size);
  const size = computed(() => {
    if (!multi.value) return fileSize(lead.value);
    if (props.group.some(file => file.missing)) return '大小未知';
    return formatBytes(props.group.reduce((total, file) => total + file.size, 0));
  });
  const timeTitle = (file: MapLifecycleItem) => [
    '最近下载：' + formatMapTime(props.summaries[file.name]?.downloaded_at),
    file.uploaded_at ? '导入：' + formatMapTime(file.uploaded_at) : '历史地图 · 无上传时间，不自动清理',
  ].join(' · ');
  const shortTime = (date: string) => formatMapTime(date).replace(/^\d{4}\//, '');
  const fileTitle = (file: MapLifecycleItem) => props.summaries[file.name]?.workshop?.title || file.title || file.name;
  const progressRows = computed(() => props.group.flatMap(file => {
    if (props.packages[file.name]?.local_dependency) return [];
    const data = props.summaries[file.name];
    const game = props.currentGame?.filename === file.name ? props.currentGame : null;
    const rows = (data?.play_progress ?? []).map(progress => ({
      name: file.name, progress, live: game?.firstMap === progress.first_map.toLowerCase() ? game : null,
      total: progress.total_chapters,
    }));
    if ((game && !rows.some(row => row.live)) || (!rows.length && isCampaign(file) && data)) {
      return [{ name: file.name, progress: undefined, live: game, total: game?.total || data?.chapter_count }, ...rows];
    }
    return rows;
  }));
</script>

<template>
  <article class="library-group" :class="{ expanded: multi && !folded }">
    <div class="lead" :class="{ selected: selectedCount && (!multi || folded) }">
      <button v-if="multi" type="button" class="fold" :aria-expanded="!folded"
        :aria-label="(folded ? '展开 ' : '收起 ') + fileTitle(lead)" @click="emit('fold')"><DownOutlined /></button>
      <input v-else type="checkbox" :checked="selected.has(lead.name)" :aria-label="'选择 ' + lead.name" @change="emit('select', lead.name)" />
      <div class="identity">
        <MapWorkshopInfo :name="lead.name" :title="summary?.title || lead.title" :workshop="summary?.workshop"
          :loading="!summary && loading[lead.name]" :disabled="!canOpen(lead.name)"
          :local-cover-version="localCovers[lead.name]"
          :preview-failed="failedPreviews.has(getWorkshopPreviewURL(summary?.workshop))"
          @details="emit('details', lead.name)" @image-error="emit('imageError', $event)" />
        <div v-if="multi" class="meta">
          {{ campaigns.length }} 个地图包 · {{ dependencies }} 个依赖包
          <span v-if="summary?.chapter_count"> · {{ summary.chapter_count }} 关</span>
          <span v-if="folded && selectedCount"> · 已选 {{ selectedCount }}</span>
          <button v-if="folded && warnings.length" type="button" class="warning" @click="emit('fold')">{{ warnings.length }} 个文件有警告</button>
        </div>
        <template v-else>
          <div v-if="summary?.error && !isCampaign(lead)" class="meta" :title="summary.error">未识别 · {{ summary.error }}</div>
          <slot name="warnings" :record="lead" />
        </template>
      </div>
      <div class="records">
        <button v-for="row in progressRows" :key="row.name + ':' + (row.progress?.first_map || '')" type="button"
          :disabled="!canOpen(row.name)" :aria-label="'查看 ' + (row.progress?.title || row.name) + ' 游玩记录'"
          @click="emit('details', row.name, 'history')">
          <span v-if="progressRows.length > 1" class="campaign-name">{{ row.progress?.title || row.name }}</span>
          <span v-if="!row.live && summaries[row.name]?.play_progress_available === false">记录暂不可用</span>
          <MapPlayRecord v-else :progress="row.progress" :live-index="row.live?.index" :total="row.live?.total || row.total" />
        </button>
        <span v-if="!progressRows.length && !summary">{{ loading[lead.name] ? '读取中…' : '摘要暂不可用' }}</span>
      </div>
      <div class="size">
        {{ size }}
        <small v-if="multi">{{ group.length }} 个文件</small>
        <small v-else :title="timeTitle(lead)">{{ lead.uploaded_at ? '导入 ' + shortTime(lead.uploaded_at) : '历史地图' }}</small>
      </div>
      <div class="operations">
        <button v-if="multi" class="more" type="button" :disabled="!canOpen(lead.name)" @click="emit('details', lead.name)">查看详情 <RightOutlined /></button>
        <slot v-else name="actions" :record="lead" :single="true" />
      </div>
    </div>
    <template v-if="multi && !folded">
      <div v-for="file in group" :key="file.name" class="file" :class="{ selected: selected.has(file.name) }">
        <input type="checkbox" :checked="selected.has(file.name)" :aria-label="'选择 ' + file.name" @change="emit('select', file.name)" />
        <div class="identity">
          <div class="info">
            <strong v-if="fileTitle(file) !== file.name" :title="fileTitle(file)">{{ fileTitle(file) }}</strong>
            <span class="kind" :class="{ dependency: !isCampaign(file) }">{{ isCampaign(file) ? '地图包' : '依赖包' }}</span>
            <button type="button" :disabled="!canOpen(file.name)" class="filename" @click="emit('details', file.name)">{{ file.name }}</button>
          </div>
          <slot name="warnings" :record="file" />
        </div>
        <span class="time" :title="timeTitle(file)">{{ file.uploaded_at ? '导入于 ' + shortTime(file.uploaded_at) : '历史地图' }}</span>
        <span class="size">{{ fileSize(file) }}</span>
        <div class="operations"><slot name="actions" :record="file" :single="false" /></div>
      </div>
    </template>
  </article>
</template>

<style scoped>
  .library-group {
    --map-cover-width: 88px; --map-cover-height: 58px; --map-title-size: 16px;
    border: 1px solid var(--map-line); border-radius: 8px; font-variant-numeric: tabular-nums;
  }
  .lead, .file {
    display: grid; grid-template-columns: 22px minmax(0, 1fr) 226px 111px 140px;
    align-items: center; gap: 16px; padding: 13px 16px; border-radius: 7px;
  }
  .lead { background: var(--map-light); }
  .expanded .lead { border-radius: 7px 7px 0 0; }
  .file { padding-block: 7px; border-radius: 0; border-top: 1px solid var(--map-line); font-size: 13px; }
  .file:last-child { border-radius: 0 0 7px 7px; }
  .file:hover { background: var(--map-light); }
  .library-group .selected { background: var(--map-selected); }
  button:not(:disabled), input { cursor: pointer; }
  button:not(:disabled):hover { color: var(--map-blue); }
  input { width: 16px; height: 16px; accent-color: var(--map-blue); justify-self: center; }
  .fold { width: 26px; height: 34px; font-size: 12px; justify-self: center; color: var(--map-muted); }
  .fold[aria-expanded=false] :deep(svg) { transform: rotate(-90deg); }
  .identity, .records, .info { min-width: 0; overflow-wrap: anywhere; }
  .identity :deep(.map-copy > span) { color: var(--map-muted); }
  .meta { margin-left: calc(var(--map-cover-width) + 12px); margin-top: 2px; }
  .meta, small, .records, .campaign-name { font-size: 12px; color: var(--map-muted); }
  .warning { margin-left: 6px; color: var(--map-amber); }
  .records button { width: 100%; display: block; text-align: left; }
  .records button:hover :deep(.record-line:first-child) { text-decoration: underline; text-underline-offset: 3px; }
  .size { text-align: right; font-weight: 500; }
  small { display: block; margin-top: 3px; font-weight: 400; }
  .operations { justify-self: end; }
  .more { font-size: 13px; color: var(--map-blue); height: 34px; }
  .more :deep(svg) { width: 11px; }
  .info { display: flex; gap: 12px; align-items: center; }
  .info strong { max-width: 45%; font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .kind { font-size: 12px; background: var(--map-pale); color: var(--map-blue); padding: 2px 7px; border-radius: 4px; white-space: nowrap; }
  .dependency { color: var(--map-muted); background: var(--map-light); }
  .filename, .time { text-align: left; color: var(--map-muted); overflow-wrap: anywhere; }
  @container (max-width: 980px) {
    .library-group { --map-cover-width: 72px; --map-cover-height: 54px; --map-title-size: 15px; }
    .lead, .file { grid-template-columns: 20px minmax(0, 1fr) 190px 92px 134px; gap: 10px; padding-inline: 11px; }
    .info { flex-wrap: wrap; gap: 4px 8px; }
    .info strong { max-width: 64%; }
    .time { font-size: 12px; }
  }
  @container (max-width: 760px) {
    .library-group { --map-cover-width: 64px; --map-cover-height: 52px; }
    .lead, .file { grid-template-columns: 18px minmax(0, 1fr) auto; gap: 6px 8px; padding: 10px 9px; }
    .lead .identity, .records { grid-column: 2 / 4; }
    .lead .size { grid-area: 3 / 2; }
    .lead .operations { grid-area: 3 / 3; }
    .size { font-size: 12px; text-align: left; }
    .file input { grid-row: 1 / 3; }
    .file .operations { grid-area: 1 / 3 / 3 / 4; }
    .file .size { grid-area: 2 / 2; color: var(--map-muted); }
    .file .time { display: none; }
    .file .filename { font-size: 12px; flex-basis: 100%; }
    .meta { margin-left: calc(var(--map-cover-width) + 8px); }
    .identity :deep(.map-preview) { width: var(--map-cover-width); height: var(--map-cover-height); flex-basis: var(--map-cover-width); }
  }
</style>
