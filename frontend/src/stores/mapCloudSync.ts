import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { api, type MapCloudSyncStatus } from '../services/api';

export const useMapCloudSyncStore = defineStore('mapCloudSync', () => {
  const status = ref<MapCloudSyncStatus>();
  const error = ref('');
  let timer: ReturnType<typeof setInterval> | undefined;
  let pending: Promise<void> | undefined;
  let session = 0;

  function refresh(): Promise<void> {
    if (pending) return pending;
    const currentSession = session;
    const request = api.getMapCloudSyncStatus().then(result => {
      if (currentSession !== session) return;
      status.value = result;
      error.value = '';
      if (result.enabled && !timer) timer = setInterval(() => void refresh(), 3000);
      if (!result.enabled && timer) {
        clearInterval(timer);
        timer = undefined;
      }
    }).catch(reason => {
      if (currentSession === session) error.value = reason instanceof Error ? reason.message : '读取云同步状态失败';
    }).finally(() => {
      if (pending === request) pending = undefined;
    });
    pending = request;
    return request;
  }

  function stop() {
    session++;
    if (timer) clearInterval(timer);
    timer = undefined;
    pending = undefined;
    status.value = undefined;
    error.value = '';
  }

  const label = computed(() => {
    if (error.value || status.value?.last_error) return '云同步异常';
    if (!status.value) return '正在检测云同步';
    if (status.value.initial_sync_pending) return '云同步待确认';
    if (status.value.running) return '云同步进行中';
    return status.value.enabled ? '云同步已启用' : '云同步已关闭';
  });

  return { status, error, label, refresh, stop };
});
