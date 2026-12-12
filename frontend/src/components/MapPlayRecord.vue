<script setup lang="ts">
  import { computed } from 'vue';
  import { CheckCircleOutlined, ClockCircleOutlined, PauseCircleOutlined, PlayCircleOutlined, StopOutlined } from '@ant-design/icons-vue';
  import type { MapPlayProgress } from '../services/api';
  import { formatMapTime, playReasonLabels } from '../utils/mapPlayProgress';

  const props = defineProps<{
    progress?: MapPlayProgress;
    liveIndex?: number;
    total?: number;
  }>();
  const totalChapters = computed(() => props.total || props.progress?.total_chapters || 0);
  const reached = computed(() => props.liveIndex || props.progress?.best_chapter || 0);
  const completedAt = computed(() => formatMapTime(props.progress?.last_completed_at));
  const state = computed(() => {
    if (props.liveIndex) return { label: '正在游玩', icon: PlayCircleOutlined, tone: 'live' };
    const record = props.progress;
    if (!record) return { label: '未游玩', icon: ClockCircleOutlined, tone: 'muted' };
    if (record.status === 'completed') return { label: '已通关', icon: CheckCircleOutlined, tone: 'won' };
    if (record.status === 'skipped') return { label: '管理员跳过', icon: StopOutlined, tone: 'muted' };
    if (record.status === 'interrupted') {
      const reason = record.reason === 'server_restart' ? '重启' : playReasonLabels[record.reason ?? ''];
      return { label: (reason || '游玩') + '中断', icon: PauseCircleOutlined, tone: 'halt' };
    }
    // 历史记录的 playing 不能代替有真人在线的实时状态。
    return { label: '游玩未结束', icon: ClockCircleOutlined, tone: 'muted' };
  });
  const description = computed(() => {
    if (state.value.tone === 'won') return completedAt.value.replace(/^\d{4}\//, '');
    const total = totalChapters.value || '?';
    if (!reached.value) return totalChapters.value ? '共 ' + total + ' 关' : '';
    return (props.liveIndex ? '当前 ' : '最远 ') + reached.value + ' / ' + total + ' 关';
  });
  const tooltip = computed(() => {
    const record = props.progress;
    return [record?.title, state.value.label, playReasonLabels[record?.reason ?? ''],
      record?.best_chapter && `最远到达第 ${record.best_chapter} 关，同一轮已完成 ${record.best_completed_chapters} 关`,
      record?.last_completed_at && '最近通关：' + completedAt.value].filter(Boolean).join(' · ');
  });
  const segment = (chapter: number) => {
    if (state.value.tone === 'won') return 'won';
    if (chapter === reached.value) return state.value.tone;
    if (chapter > reached.value) return '';
    // 跳关时最远关数并不等于已完成关数。
    const cleared = props.liveIndex ? props.progress?.completed_chapters : props.progress?.best_completed_chapters;
    return chapter <= (cleared ?? 0) ? 'won' : '';
  };
</script>

<template>
  <span class="play-record" :title="tooltip">
    <span class="record-line">
      <span :class="state.tone"><component :is="state.icon" /> {{ state.label }}</span>
      <small>{{ description }}</small>
    </span>
    <span v-if="totalChapters" class="segments" aria-hidden="true">
      <span v-for="chapter in totalChapters" :key="chapter" :class="segment(chapter)" />
    </span>
    <span v-if="progress?.last_completed_at && state.tone !== 'won'" class="record-line history">
      <span class="won"><CheckCircleOutlined /> 历史已通关</span>
      <time :datetime="progress.last_completed_at">{{ completedAt.replace(/^\d{4}\//, '') }}</time>
    </span>
  </span>
</template>

<style scoped>
  .play-record {
    --muted: #657285; --track: #dbe2eb; --live: #1765d9; --won: #158259; --halt: #a76417;
    display: flex; flex-direction: column; gap: 5px; width: 100%; padding-block: 3px;
    font-size: 13px; line-height: 1.45; text-align: left; font-variant-numeric: tabular-nums;
  }
  :global(.dark .play-record) {
    --muted: #a1adbc; --track: #414b57; --live: #86b8ff; --won: #65d9a2; --halt: #f5b765;
  }
  .record-line { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 3px 5px; }
  .record-line > span { display: inline-flex; gap: 5px; align-items: center; font-weight: 500; }
  .history, small { font-size: 12px; color: var(--muted); }
  .segments { display: flex; gap: 4px; color: var(--track); }
  .segments > span { flex: 1; height: 5px; border-radius: 2px; background: currentColor; }
  .won { color: var(--won); }
  .live { color: var(--live); }
  .halt { color: var(--halt); }
  .muted { color: var(--muted); }
</style>
