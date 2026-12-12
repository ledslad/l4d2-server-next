import { computed, onBeforeUnmount, ref, watch, type Ref } from 'vue';
import { officialMaps } from '../data/officialMaps';
import { api, type MapMissionCampaign } from '../services/api';

export function useCurrentMapProgress(
  active: Readonly<Ref<boolean>>,
  refreshSummaries: () => Promise<void>
) {
  const mapCode = ref('');
  const campaign = ref<MapMissionCampaign>();
  const players = ref('');
  const unavailable = ref(false);
  let timer: number | undefined;
  let generation = 0;
  let controller: AbortController | undefined;

  const chapterIndex = computed(() =>
    campaign.value?.Chapters.findIndex((chapter) => chapter.Code.toLowerCase() === mapCode.value) ?? -1
  );
  const isPlaying = computed(() =>
    !unavailable.value && Number.parseInt(players.value, 10) > 0
  );

  const currentGame = computed(() => {
    const current = campaign.value;
    if (!active.value || !isPlaying.value || !current?.VpkName || chapterIndex.value < 0) return null;
    return {
      filename: current.VpkName,
      firstMap: current.Chapters[0]?.Code.toLowerCase(),
      index: chapterIndex.value + 1,
      total: current.Chapters.length,
    };
  });

  const matchesMap = (entry: { Chapters: MapMissionCampaign['Chapters'] }, code: string) =>
    entry.Chapters.some((chapter) => chapter.Code.toLowerCase() === code);

  const refreshStatus = async (request: number, signal: AbortSignal) => {
    try {
      const status = await api.getStatus(signal);
      if (request !== generation) return;
      const code = String(status.Map ?? '').trim().split(/\s+/, 1)[0]?.toLowerCase();
      if (!code) throw new Error('Server did not return a map');
      if (code !== mapCode.value) {
        mapCode.value = code;
        campaign.value = undefined;
      }
      players.value = String(status.Players ?? '');
      unavailable.value = false;

      if (!campaign.value) {
        const official = officialMaps.find((entry) => matchesMap(entry, code));
        if (official) {
          campaign.value = { ...official, VpkName: '' };
        } else {
          const campaigns = await api.getRconMapList(signal);
          if (request !== generation) return;
          campaign.value = campaigns?.find((entry) => matchesMap(entry, code));
        }
      }
    } catch (error) {
      if (request === generation) {
        unavailable.value = true;
        console.warn('Failed to refresh current map status', error);
      }
    }
  };

  const refresh = async (request: number) => {
    if (!active.value || document.hidden || request !== generation) return;
    const started = performance.now();
    controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    // 游玩摘要独立于 RCON 刷新，包括刚离开的地图；换图期间 RCON 失败也不能让记录停在旧关卡。
    const results = await Promise.allSettled([refreshStatus(request, signal), refreshSummaries()]);
    if (request !== generation) return;
    if (results[1]?.status === 'rejected') console.warn('Failed to refresh map play summaries', results[1].reason);
    if (active.value && !document.hidden) {
      timer = window.setTimeout(() => void refresh(request), Math.max(0, 15000 - (performance.now() - started)));
    }
  };

  const restart = () => {
    window.clearTimeout(timer);
    controller?.abort();
    generation++;
    if (active.value && !document.hidden) void refresh(generation);
  };

  document.addEventListener('visibilitychange', restart);
  watch(active, restart, { immediate: true });
  onBeforeUnmount(() => {
    generation++;
    controller?.abort();
    window.clearTimeout(timer);
    document.removeEventListener('visibilitychange', restart);
  });

  return currentGame;
}
