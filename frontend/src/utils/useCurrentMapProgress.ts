import { computed, onBeforeUnmount, ref, watch, type Ref } from 'vue';
import { officialMaps } from '../data/officialMaps';
import { api, type MapMissionCampaign, type MapSummaryItem } from '../services/api';

export function useCurrentMapProgress(
  active: Readonly<Ref<boolean>>,
  onSummary: (filename: string, item: MapSummaryItem) => void
) {
  const mapCode = ref('');
  const campaign = ref<MapMissionCampaign>();
  const progress = ref<MapSummaryItem['play_progress']>();
  const players = ref('');
  const unavailable = ref(false);
  let timer: number | undefined;
  let generation = 0;

  const chapterIndex = computed(() =>
    campaign.value?.Chapters.findIndex((chapter) => chapter.Code.toLowerCase() === mapCode.value) ?? -1
  );
  const currentProgress = computed(() =>
    progress.value?.find((entry) => entry.first_map === campaign.value?.Chapters[0]?.Code.toLowerCase()
      && (entry.status === 'playing' || (entry.status === 'completed' && entry.current_chapter.toLowerCase() === mapCode.value)))
  );
  const isPlaying = computed(() =>
    !unavailable.value && Number.parseInt(players.value, 10) > 0
  );

  const currentGame = computed(() => {
    const current = campaign.value;
    if (!active.value || !isPlaying.value || !current?.VpkName || chapterIndex.value < 0) return null;
    return {
      filename: current.VpkName,
      index: chapterIndex.value + 1,
      total: current.Chapters.length,
      completed: currentProgress.value?.completed_chapters ?? 0,
    };
  });

  const matchesMap = (entry: { Chapters: MapMissionCampaign['Chapters'] }, code: string) =>
    entry.Chapters.some((chapter) => chapter.Code.toLowerCase() === code);

  const refresh = async (request: number) => {
    if (!active.value || document.hidden || request !== generation) return;
    try {
      const status = await api.getStatus();
      if (request !== generation) return;
      const code = String(status.Map ?? '').trim().split(/\s+/, 1)[0]?.toLowerCase();
      if (!code) throw new Error('Server did not return a map');
      if (code !== mapCode.value) {
        mapCode.value = code;
        campaign.value = undefined;
        progress.value = undefined;
      }
      players.value = String(status.Players ?? '');
      unavailable.value = false;

      if (!campaign.value) {
        const official = officialMaps.find((entry) => matchesMap(entry, code));
        if (official) {
          campaign.value = { ...official, VpkName: '' };
        } else {
          const campaigns = await api.getRconMapList();
          if (request !== generation) return;
          campaign.value = campaigns?.find((entry) => matchesMap(entry, code));
        }
      }

      const filename = campaign.value?.VpkName;
      if (filename) {
        const summaries = await api.getMapSummaries([filename]);
        if (request !== generation) return;
        const item = summaries[filename];
        if (item) {
          progress.value = item.play_progress;
          onSummary(filename, item);
        }
      }
    } catch {
      if (request === generation) unavailable.value = true;
    } finally {
      if (request === generation && active.value && !document.hidden) {
        timer = window.setTimeout(() => void refresh(request), 15000);
      }
    }
  };

  const restart = () => {
    window.clearTimeout(timer);
    generation++;
    if (active.value && !document.hidden) void refresh(generation);
  };

  document.addEventListener('visibilitychange', restart);
  watch(active, restart, { immediate: true });
  onBeforeUnmount(() => {
    generation++;
    window.clearTimeout(timer);
    document.removeEventListener('visibilitychange', restart);
  });

  return currentGame;
}
