<script setup lang="ts">
  import { ref, computed, onMounted, onBeforeUnmount, onUnmounted, onActivated, onDeactivated, h, watch } from 'vue';
  defineOptions({ name: 'Maps' });
  import {
    api,
    type MapDictionaryChapterInspection,
    type MapMissionCampaign,
    type MapPlayProgress,
    type MapPackageReference,
    type MapPackageRelations,
    type MapSummaryItem,
    type MapWorkshopMeta,
  } from '../services/api';
  import { useAuthStore } from '../stores/auth';
  import { formatMapTime, playStatusLabels, playStatusColors, playEventLabels, playReasonLabels } from '../utils/mapPlayProgress';
  import MapGlobalScriptsModal from '../components/MapGlobalScriptsModal.vue';
  import MapScriptOverridesModal from '../components/MapScriptOverridesModal.vue';
  import MapHotReloadSetting from '../components/settings/MapHotReloadSetting.vue';
  import MapHotReloadButton from '../components/MapHotReloadButton.vue';
  import MapQueueButton from '../components/MapQueueButton.vue';
  import MapUploadPanel from '../components/MapUploadPanel.vue';
  import MapWorkshopInfo from '../components/MapWorkshopInfo.vue';
  import MapRemovalResult from '../components/MapRemovalResult.vue';
  import { useMapLifecycle } from '../composables/useMapLifecycle';
  import { formatMapUploadTime } from '../utils/mapLifecycle';
  import { formatBytes } from '../utils/format';
  import { getWorkshopPreviewURL, getWorkshopSteamURL } from '../utils/mapWorkshop';
  import MapDownloadPanel from '../components/MapDownloadPanel.vue';
  import MapSyncProtection from '../components/MapSyncProtection.vue';
  import { useCurrentMapProgress } from '../utils/useCurrentMapProgress';
  import { message, Modal } from 'ant-design-vue';
  import { comparePackageNames, groupMapPackages, packageGroupRowClasses } from '../utils/mapPackageGroups';
  import {
    ReloadOutlined,
    DeleteOutlined,
    FileTextOutlined,
    ExclamationCircleOutlined,
    EditOutlined,
    CompressOutlined,
    SettingOutlined,
    LinkOutlined,
    LockOutlined,
    UnlockOutlined,
  } from '@ant-design/icons-vue';

  const authStore = useAuthStore();
  const isAdmin = computed(() => authStore.isAdmin);
  const activeTab = ref('local');
  const {
    maps: lifecycleMaps,
    selectedRowKeys,
    loading,
    loadError,
    removing,
    lockingMaps,
    removalFeedback,
    loadMaps,
    setMapLocked,
    removeMaps,
  } = useMapLifecycle();
  const maps = computed(() => lifecycleMaps.value.map((item) => ({
    ...item,
    size: item.missing ? 'unknown' : item.size_label || formatBytes(item.size),
  })));
  const lockedMapCount = computed(() => lifecycleMaps.value.filter((item) => item.locked).length);
  const historicalMapCount = computed(() => lifecycleMaps.value.filter((item) => !item.uploaded_at).length);
  const mapSummaries = ref<Record<string, MapSummaryItem>>({});
  const mapSummaryLoading = ref<Record<string, boolean>>({});
  const summaryRequests = new Map<string, number>();
  let summaryRequestId = 0;
  let summaryDisposed = false;
  const viewActive = ref(true);
  const mapPackages = ref<Record<string, MapPackageRelations>>({});
  const packageError = ref(false);
  let packageRequest: AbortController | undefined;
  const relatedPackages = computed(() => {
    const result: Record<string, MapPackageReference[]> = {};
    for (const [name, relations] of Object.entries(mapPackages.value)) {
      const references = new Map<string, MapPackageReference>();
      for (const item of [...(relations.dependencies || []), ...(relations.dependency_of || [])]) {
        if (item.name !== name) references.set(item.name, item);
      }
      result[name] = [...references.values()].sort((left, right) => comparePackageNames(left.title, right.title));
    }
    return result;
  });
  const detailPackages = computed(() => relatedPackages.value[detailMapName.value] ?? []);

  const loadMapPackages = async () => {
    packageRequest?.abort();
    const request = new AbortController();
    packageRequest = request;
    packageError.value = false;
    try {
      const items = await api.getMapPackageRelations(request.signal);
      if (!request.signal.aborted) mapPackages.value = items;
    } catch {
      if (!request.signal.aborted) packageError.value = true;
    }
  };
  const currentGame = useCurrentMapProgress(
    computed(() => viewActive.value && activeTab.value === 'local'),
    (filename, summary) => {
      mapSummaries.value = { ...mapSummaries.value, [filename]: summary };
    }
  );
  const searchQuery = ref('');
  const trimmingMaps = ref<Record<string, boolean>>({});
  const renameVisible = ref(false);
  const renamingMap = ref(false);
  const renameOldName = ref('');
  const renameNewName = ref('');
  const detailVisible = ref(false);
  const detailLoading = ref(false);
  const detailMapName = ref('');
  const detailCampaigns = ref<MapMissionCampaign[]>([]);
  const detailProgress = ref<MapPlayProgress[]>([]);
  const detailProgressAvailable = ref(true);
  const detailWorkshop = ref<MapWorkshopMeta | null>(null);
  const detailError = ref('');
  const failedPreviewURLs = ref(new Set<string>());
  let detailRequestID = 0;
  const globalScriptsVisible = ref(false);
  const globalScriptsMapName = ref('');
  const scriptOverridesVisible = ref(false);
  const scriptOverridesMapName = ref('');
  const hotReloadConfigVisible = ref(false);
  const detailCampaignTitle = computed(() =>
    detailCampaigns.value.map((campaign) => campaign.Title || '未命名战役').join(' / ')
  );
  const detailModalTitle = computed(
    () => `地图详情 - ${detailWorkshop.value?.title || detailCampaignTitle.value || detailMapName.value}`
  );

  // Local Maps Logic
  type LocalMap = typeof maps.value[number];
  const compareMaps = (left: LocalMap, right: LocalMap) =>
    comparePackageNames(left.title || left.name, right.title || right.name) || comparePackageNames(left.name, right.name);
  const packageGroups = computed(() => groupMapPackages(
    maps.value,
    (map) => relatedPackages.value[map.name]?.map((item) => item.name) ?? [],
    compareMaps,
    (map) => mapPackages.value[map.name]?.has_chapters ? 2 : Number(!!mapPackages.value[map.name]?.dependencies?.length),
  ).sort(([left], [right]) => compareMaps(left, right)));
  const filteredGroups = computed(() => {
    const q = searchQuery.value.trim().toLowerCase();
    if (!q) return packageGroups.value;
    return packageGroups.value.filter((group) => group.some((map) => {
      const summary = mapSummaries.value[map.name];
      return [map.name, map.title, summary?.workshop?.title, summary?.workshop?.author,
        summary?.workshop?.workshop_id, summary?.title, ...(summary?.campaigns ?? [])]
        .some((value) => value?.toLowerCase().includes(q));
    }));
  });
  const groupRowClasses = computed(() => packageGroupRowClasses(packageGroups.value));
  const mapRowClass = (map: LocalMap) => groupRowClasses.value.get(map.name) ?? '';

  const onSelectChange = (keys: any[]) => {
    selectedRowKeys.value = keys;
  };

  const confirmDeleteMaps = (names: string[]) => {
    if (removing.value || names.length === 0) return;
    const targets = [...names];
    const selected = lifecycleMaps.value.filter((item) => targets.includes(item.name));
    const revisions = Object.fromEntries(selected.map((item) => [item.name, item.revision]));
    const protectedCount = selected.filter((item) => item.locked).length;
    Modal.confirm({
      title: `删除选中的 ${targets.length} 个地图？`,
      icon: () => h(ExclamationCircleOutlined),
      content: `预计删除 ${targets.length - protectedCount} 个，保留已锁定的 ${protectedCount} 个。服务器会再次核对锁定状态；删除无法撤销。`,
      okText: '确认删除',
      okType: 'danger',
      onOk: () => removeMaps(targets, revisions),
    });
  };

  const batchDeleteMaps = () => confirmDeleteMaps(selectedRowKeys.value);

  const deleteMap = async (name: string) => {
    confirmDeleteMaps([name]);
  };

  const toggleMapLock = async (name: string) => {
    if (!isAdmin.value || removing.value) return;
    const item = lifecycleMaps.value.find((map) => map.name === name);
    if (!item) return;
    const locked = !item.locked;
    try {
      await setMapLocked(item, locked);
      message.success(locked ? '地图已锁定，删除和自动清理时均会保留' : '地图已解锁');
    } catch (error) {
      message.error(`更新锁定状态失败：${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const trimMap = async (name: string) => {
    Modal.confirm({
      title: `确定要精简地图 ${name} 吗？`,
      icon: () => h(ExclamationCircleOutlined),
      content: '精简成功后会替换当前VPK文件。精简后的地图仅适合服务端使用，不适合客户端本地使用。',
      okText: '精简',
      onOk: async () => {
        trimmingMaps.value = { ...trimmingMaps.value, [name]: true };
        try {
          const result = await api.trimMap(name);
          if (result.trimmed) {
            message.success(result.message || `精简成功，节省 ${result.saved_size_label}`);
          } else {
            message.info(result.message || '当前地图无需精简');
          }
          loadMaps();
          loadMapSummaries([name]);
        } catch (e: any) {
          message.error('精简失败: ' + e.message);
        } finally {
          trimmingMaps.value = { ...trimmingMaps.value, [name]: false };
        }
      },
    });
  };

  const openRenameModal = (name: string) => {
    renameOldName.value = name;
    renameNewName.value = name;
    renameVisible.value = true;
  };

  const openMapDetail = async (name: string) => {
    if (!canOpenMapDetail(name)) return;

    detailMapName.value = name;
    detailCampaigns.value = [];
    detailProgress.value = [];
    detailProgressAvailable.value = true;
    detailWorkshop.value = mapSummaries.value[name]?.workshop || null;
    detailError.value = '';
    detailVisible.value = true;
    detailLoading.value = true;
    const requestID = ++detailRequestID;
    try {
      const detail = await api.getMapMissionDetail(name);
      if (requestID !== detailRequestID) return;
      detailMapName.value = detail.name || name;
      detailCampaigns.value = detail.campaigns || [];
      detailProgress.value = detail.play_progress || [];
      detailProgressAvailable.value = detail.play_progress_available !== false;
      detailWorkshop.value = detail.workshop || detailWorkshop.value;
    } catch (e: any) {
      if (requestID !== detailRequestID) return;
      detailError.value = '获取章节信息失败: ' + e.message;
    } finally {
      if (requestID === detailRequestID) detailLoading.value = false;
    }
  };

  const submitRenameMap = async () => {
    const newName = renameNewName.value.trim();
    if (!renameOldName.value || !newName) {
      message.error('请输入新的地图名称');
      return;
    }

    renamingMap.value = true;
    try {
      const result = await api.renameMap(renameOldName.value, newName);
      selectedRowKeys.value = selectedRowKeys.value.map((key) =>
        key === renameOldName.value ? result.name : key
      );
      message.success(result.message || '重命名成功');
      renameVisible.value = false;
      loadMaps();
    } catch (e: any) {
      message.error('重命名失败: ' + e.message);
    } finally {
      renamingMap.value = false;
    }
  };

  const confirmClearMaps = async () => {
    if (removing.value) return;
    Modal.confirm({
      title: '清空未锁定的地图？',
      icon: () => h(ExclamationCircleOutlined),
      content: `当前有 ${lockedMapCount.value} 个锁定地图将保留。无上传时间的历史地图也会被手动清空；删除无法撤销。`,
      okType: 'danger',
      okText: '清空未锁定地图',
      onOk: () => removeMaps(),
    });
  };

  const openHotReloadConfig = () => {
    if (!isAdmin.value) return;
    hotReloadConfigVisible.value = true;
  };

  const mapColumns = [
    { title: '地图名称', dataIndex: 'name', key: 'name' },
    { title: '游玩进度', key: 'progress', width: '10%' },
    { title: '类型', key: 'type', width: 90 },
    { title: '最近下载', key: 'downloaded', width: '14%' },
    { title: '大小', dataIndex: 'size', key: 'size', width: 104 },
    { title: '操作', key: 'action', width: 212, align: 'right' as const },
  ];

  const mapDetailChapterColumns = [
    { title: '章节名', dataIndex: 'Title', key: 'title', width: 180 },
    { title: '地图代码', dataIndex: 'Code', key: 'code', width: 150 },
    { title: '模式', key: 'modes', width: 360 },
  ];

  const page = ref(1);
  const pageSize = ref(10);
  const pageSizeOptions = [10, 20, 50, 100].map((size) => ({ value: size, label: `每页 ${size} 条` }));
  const mapCount = computed(() => filteredGroups.value.reduce((count, group) => count + group.length, 0));
  const pages = computed(() => {
    const result: LocalMap[][] = [];
    let rows: LocalMap[] = [];
    for (const group of filteredGroups.value) {
      if (rows.length && rows.length + group.length > pageSize.value) {
        result.push(rows);
        rows = [];
      }
      rows.push(...group);
    }
    if (rows.length) result.push(rows);
    return result;
  });
  const currentPage = computed(() => Math.min(page.value, Math.max(1, pages.value.length)));
  const currentPageMaps = computed(() => pages.value[currentPage.value - 1] ?? []);
  watch(currentPage, (value) => { page.value = value; });
  watch(pageSize, () => { page.value = 1; });

  const currentPageMapNames = computed(() => currentPageMaps.value.map((map) => map.name));
  const currentPageMapNamesKey = computed(() => currentPageMaps.value.map((map) => `${map.name}\0${map.revision}`).join('\0'));

  const loadMapSummaries = async (names: string[]) => {
    const uniqueNames = Array.from(new Set(names.filter(Boolean)));

    if (uniqueNames.length === 0) {
      return;
    }

    const requestId = ++summaryRequestId;
    const revisions = new Map(lifecycleMaps.value.map((item) => [item.name, item.revision]));
    uniqueNames.forEach((name) => summaryRequests.set(name, requestId));

    const loadingPatch = uniqueNames.reduce<Record<string, boolean>>((acc, name) => {
      acc[name] = true;
      return acc;
    }, {});
    mapSummaryLoading.value = { ...mapSummaryLoading.value, ...loadingPatch };

    try {
      const items = await api.getMapSummaries(uniqueNames);
      if (summaryDisposed) return;
      const currentRevisions = new Map(lifecycleMaps.value.map((item) => [item.name, item.revision]));
      const currentItems = Object.fromEntries(Object.entries(items).filter(([name]) =>
        summaryRequests.get(name) === requestId && revisions.get(name) === currentRevisions.get(name)
      ));
      mapSummaries.value = { ...mapSummaries.value, ...currentItems };
    } catch (e) {
      console.error('Failed to load map summaries', e);
    } finally {
      if (summaryDisposed) return;
      const nextLoading = { ...mapSummaryLoading.value };
      uniqueNames.forEach((name) => {
        if (summaryRequests.get(name) === requestId) nextLoading[name] = false;
      });
      mapSummaryLoading.value = nextLoading;
    }
  };

  const loadCurrentPageMapSummaries = () => loadMapSummaries(currentPageMapNames.value);

  const loadSearchMapSummaries = () => {
    if (!searchQuery.value.trim()) return;
    loadMapSummaries(maps.value.map((map) => map.name));
  };

  const getMapSummaryTitle = (name: string) => mapSummaries.value[name]?.title || '';
  const getMapSummaryChapterCount = (name: string) => mapSummaries.value[name]?.chapter_count || 0;
  const canOpenMapDetail = (name: string) =>
    getMapSummaryChapterCount(name) > 0 || !!mapSummaries.value[name]?.workshop || !!mapPackages.value[name];
  const getMapSummaryError = (name: string) => mapSummaries.value[name]?.error || '';
  const isMapSummaryLoading = (name: string) => !!mapSummaryLoading.value[name];
  const getMapSteamURL = (name: string) => getWorkshopSteamURL(mapSummaries.value[name]?.workshop);
  const isPreviewFailed = (workshop?: MapWorkshopMeta | null) =>
    failedPreviewURLs.value.has(getWorkshopPreviewURL(workshop));
  const markPreviewFailed = (url: string) => {
    failedPreviewURLs.value = new Set([...failedPreviewURLs.value, url]);
  };

  const getMapInspection = (name: string) => mapSummaries.value[name]?.inspection;

  const getMissingDictionaryChapters = (name: string) =>
    (getMapInspection(name)?.dictionary.chapters || []).filter(
      (chapter) => chapter.status === 'missing'
    );

  const getUnreadableDictionaryChapters = (name: string) =>
    (getMapInspection(name)?.dictionary.chapters || []).filter(
      (chapter) => chapter.status === 'unreadable'
    );

  const hasDictionaryInspectionError = (name: string) =>
    getMapInspection(name)?.dictionary.status === 'unreadable' ||
    getUnreadableDictionaryChapters(name).length > 0;

  const getGlobalScriptCount = (name: string) => {
    const globalScriptsInspection = getMapInspection(name)?.global_scripts;
    if (globalScriptsInspection?.status !== 'detected') return 0;
    return globalScriptsInspection.files?.length || 0;
  };

  const getScriptOverrideCount = (name: string) => {
    const scriptOverridesInspection = getMapInspection(name)?.script_overrides;
    if (scriptOverridesInspection?.status !== 'detected') return 0;
    return scriptOverridesInspection.files?.length || 0;
  };
  const hasMapInspectionWarnings = (name: string) =>
    getMissingDictionaryChapters(name).length > 0 ||
    hasDictionaryInspectionError(name) ||
    getGlobalScriptCount(name) > 0 ||
    getScriptOverrideCount(name) > 0;

  const getChapterDisplayName = (chapter: MapDictionaryChapterInspection) => {
    const campaignTitle = chapter.campaign_title?.trim();
    const chapterTitle = chapter.chapter_title?.trim();
    if (campaignTitle && chapterTitle) return `${campaignTitle} / ${chapterTitle}`;
    if (chapterTitle) return chapterTitle;
    if (campaignTitle) return campaignTitle;
    return chapter.chapter_code?.trim() || chapter.bsp_path?.trim() || '未知章节';
  };

  const getChapterDisplayCode = (chapter: MapDictionaryChapterInspection) => {
    if (!chapter.campaign_title?.trim() && !chapter.chapter_title?.trim()) return '';
    return chapter.chapter_code?.trim() || chapter.bsp_path?.trim() || '';
  };

  const activatePopoverTag = (event: KeyboardEvent) => {
    (event.currentTarget as HTMLElement | null)?.click();
  };

  // 表格单元格的浮层挂到 body：App 级 getPopupContainer 返回触发元素的父节点，
  // 而该节点未定位、最近的定位祖先却是 position: relative 的 td，
  // 会让气泡偏移到表头位置。
  const getBody = () => document.body;

  const openGlobalScripts = (mapName: string) => {
    globalScriptsMapName.value = mapName;
    globalScriptsVisible.value = true;
  };

  const openScriptOverrides = (mapName: string) => {
    scriptOverridesMapName.value = mapName;
    scriptOverridesVisible.value = true;
  };

  const handleGlobalScriptsUpdated = (mapName: string) => {
    void Promise.all([loadMaps(), loadMapSummaries([mapName])]);
  };

  watch(searchQuery, () => {
    page.value = 1;
    loadSearchMapSummaries();
  });

  watch(maps, () => {
    loadSearchMapSummaries();
    if (maps.value.length) {
      void loadMapPackages();
    } else {
      packageRequest?.abort();
      mapPackages.value = {};
      packageError.value = false;
    }
  });

  watch(currentPageMapNamesKey, () => {
    loadCurrentPageMapSummaries();
  });

  onMounted(() => {
    loadMaps();
  });
  onActivated(() => { viewActive.value = true; });
  onDeactivated(() => { viewActive.value = false; });
  onBeforeUnmount(() => {
    summaryDisposed = true;
    packageRequest?.abort();
  });

  onUnmounted(() => {
    detailRequestID++;
  });
</script>

<template>
  <div class="maps-page h-full">
    <a-tabs v-model:activeKey="activeTab" type="card">
      <a-tab-pane key="local" tab="地图管理">
        <div class="maps-list grid min-w-0 gap-4">
          <a-alert v-if="packageError" type="warning" show-icon message="地图包关系暂不可用">
            <template #action><a-button size="small" @click="loadMapPackages">重试</a-button></template>
          </a-alert>
          <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <span class="mr-1">共 {{ maps.length }} 个地图</span>
            <a-tag color="gold" class="!m-0"><LockOutlined /> 已锁定 {{ lockedMapCount }}</a-tag>
            <a-tag class="!m-0">历史地图 {{ historicalMapCount }}</a-tag>
            <span class="hidden sm:inline">锁定地图始终保留；历史地图不参与自动清理</span>
          </div>
          <a-alert v-if="loadError" class="map-load-alert" type="error" show-icon :message="`加载地图列表失败：${loadError}`" description="当前列表可能不是最新状态，请重新读取后核对。">
            <template #action><a-button size="small" :loading="loading" @click="loadMaps">重试</a-button></template>
          </a-alert>
          <MapRemovalResult v-if="removalFeedback" :feedback="removalFeedback" @close="removalFeedback = null" />
          <!-- Actions Bar -->
          <div class="maps-toolbar flex min-w-0 flex-col justify-between gap-4 xl:flex-row">
            <div class="min-w-0 w-full xl:w-1/3 xl:max-w-sm xl:shrink-0">
              <a-input-search v-model:value="searchQuery" placeholder="搜索地图名称、作者或 Workshop ID" allow-clear />
            </div>
            <div class="flex min-w-0 flex-wrap gap-2">
              <a-button
                v-if="selectedRowKeys.length > 0"
                danger
                @click="batchDeleteMaps"
                :loading="removing"
                :disabled="removing || Boolean(loadError)"
                class="!flex !items-center !justify-center"
              >
                <template #icon><delete-outlined /></template>
                删除选中
                ({{ selectedRowKeys.length }})
              </a-button>
              <a-button
                @click="loadMaps"
                :loading="loading"
                class="!flex !items-center !justify-center"
              >
                <template #icon><reload-outlined /></template>
                刷新
              </a-button>
              <a-button-group class="!flex">
                <MapHotReloadButton />
                <a-button
                  v-if="isAdmin"
                  @click="openHotReloadConfig"
                  class="!flex !min-w-10 !items-center !justify-center"
                  title="设置热重载指令"
                >
                  <template #icon><setting-outlined /></template>
                </a-button>
              </a-button-group>
              <MapQueueButton />
              <a-button
                danger
                @click="confirmClearMaps"
                :loading="removing"
                :disabled="removing || loading || Boolean(loadError) || maps.length === 0"
                class="!flex !items-center !justify-center"
              >
                <template #icon><delete-outlined /></template>
                清空地图
              </a-button>
            </div>
          </div>

          <!-- Maps Table -->
          <a-table
            :columns="mapColumns"
            :dataSource="currentPageMaps"
            :loading="loading"
            :pagination="false"
            :row-class-name="mapRowClass"
            rowKey="name"
            class="map-catalog-table"
            table-layout="fixed"
            :row-selection="{ selectedRowKeys: selectedRowKeys, onChange: onSelectChange, preserveSelectedRowKeys: true }"
            :scroll="{ x: 1120 }"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'name'">
                <div class="min-w-0">
                  <MapWorkshopInfo
                    :name="record.name"
                    :title="getMapSummaryTitle(record.name) || record.title"
                    :workshop="mapSummaries[record.name]?.workshop"
                    :loading="isMapSummaryLoading(record.name)"
                    :disabled="!canOpenMapDetail(record.name)"
                    :preview-failed="isPreviewFailed(mapSummaries[record.name]?.workshop)"
                    @details="openMapDetail(record.name)"
                    @image-error="markPreviewFailed"
                  />
                  <div
                    v-if="record.locked || record.error || (!isMapSummaryLoading(record.name) && hasMapInspectionWarnings(record.name))"
                    class="map-warnings"
                  >
                    <a-tag v-if="record.locked" color="gold" class="!m-0"><LockOutlined /> 已锁定</a-tag>
                    <span v-if="record.error" class="text-amber-600 dark:text-amber-400">{{ record.error }}</span>
                    <template v-if="!isMapSummaryLoading(record.name)">
                      <a-popover
                        v-if="getMissingDictionaryChapters(record.name).length > 0"
                        title="缺失字典的章节"
                        trigger="click"
                        placement="bottomLeft"
                        overlayClassName="map-inspection-popover"
                        :getPopupContainer="getBody"
                      >
                        <template #content>
                          <div class="map-inspection-list" role="list">
                            <div
                              v-for="chapter in getMissingDictionaryChapters(record.name)"
                              :key="chapter.bsp_path"
                              class="map-inspection-item"
                              role="listitem"
                            >
                              <div class="map-inspection-primary">
                                {{ getChapterDisplayName(chapter) }}
                              </div>
                              <div
                                v-if="getChapterDisplayCode(chapter)"
                                class="map-inspection-secondary"
                              >
                                {{ getChapterDisplayCode(chapter) }}
                              </div>
                            </div>
                          </div>
                        </template>
                        <a-tag
                          color="red"
                          class="clickable-risk-tag"
                          role="button"
                          tabindex="0"
                          @keydown.enter.prevent.stop="activatePopoverTag"
                          @keydown.space.prevent.stop="activatePopoverTag"
                        >
                          字典缺失 {{ getMissingDictionaryChapters(record.name).length }}
                        </a-tag>
                      </a-popover>

                      <a-popover
                        v-if="hasDictionaryInspectionError(record.name)"
                        title="字典检测异常"
                        trigger="click"
                        placement="bottomLeft"
                        overlayClassName="map-inspection-popover"
                        :getPopupContainer="getBody"
                      >
                        <template #content>
                          <div
                            v-if="getUnreadableDictionaryChapters(record.name).length > 0"
                            class="map-inspection-list"
                            role="list"
                          >
                            <div
                              v-for="chapter in getUnreadableDictionaryChapters(record.name)"
                              :key="chapter.bsp_path"
                              class="map-inspection-item"
                              role="listitem"
                            >
                              <div class="map-inspection-primary">{{ chapter.bsp_path }}</div>
                              <div class="map-inspection-secondary">
                                {{ chapter.message || '无法解析 BSP' }}
                              </div>
                            </div>
                          </div>
                          <div v-else class="map-inspection-empty">
                            无法解析 VPK 目录或 BSP 内容。
                          </div>
                        </template>
                        <a-tag
                          color="orange"
                          class="clickable-risk-tag"
                          role="button"
                          tabindex="0"
                          @keydown.enter.prevent.stop="activatePopoverTag"
                          @keydown.space.prevent.stop="activatePopoverTag"
                        >
                          字典检测异常
                        </a-tag>
                      </a-popover>

                      <a-tag
                        v-if="getGlobalScriptCount(record.name) > 0"
                        color="orange"
                        class="clickable-risk-tag"
                        role="button"
                        tabindex="0"
                        @click="openGlobalScripts(record.name)"
                        @keydown.enter.prevent.stop="openGlobalScripts(record.name)"
                        @keydown.space.prevent.stop="openGlobalScripts(record.name)"
                      >
                        存在全局脚本 {{ getGlobalScriptCount(record.name) }}
                      </a-tag>

                      <a-tag
                        v-if="getScriptOverrideCount(record.name) > 0"
                        color="red"
                        class="clickable-risk-tag"
                        role="button"
                        tabindex="0"
                        @click="openScriptOverrides(record.name)"
                        @keydown.enter.prevent.stop="openScriptOverrides(record.name)"
                        @keydown.space.prevent.stop="openScriptOverrides(record.name)"
                      >
                        脚本覆盖 {{ getScriptOverrideCount(record.name) }}
                      </a-tag>
                    </template>
                  </div>
                </div>
              </template>
              <template v-else-if="column.key === 'progress'">
                <div v-if="currentGame && currentGame.filename === record.name" class="map-progress">
                  <a-tag :color="playStatusColors.playing">游玩中 {{ currentGame.index }}/{{ currentGame.total }}</a-tag>
                  <span>已完成 {{ currentGame.completed }} 关</span>
                </div>
                <template v-else>
                  <div v-for="progress in mapSummaries[record.name]?.play_progress" :key="progress.first_map" class="map-progress">
                    <a-tag :color="progress.status === 'playing' ? 'default' : playStatusColors[progress.status]">
                      {{ progress.status === 'playing' ? '最近游玩' : playStatusLabels[progress.status] || progress.status }}
                    </a-tag>
                    <span>已完成 {{ progress.completed_chapters }} 关</span>
                  </div>
                  <span v-if="!mapSummaries[record.name]?.play_progress?.length" class="text-gray-500">—</span>
                </template>
              </template>
              <template v-else-if="column.key === 'type'">
                <a-tag v-if="mapPackages[record.name]?.has_chapters || getMapSummaryChapterCount(record.name) > 0" color="blue" class="!m-0">地图包</a-tag>
                <a-tag v-else-if="relatedPackages[record.name]?.length" color="gold" class="!m-0">依赖包</a-tag>
                <span
                  v-else-if="!isMapSummaryLoading(record.name) && getMapSummaryError(record.name)"
                  class="map-secondary"
                  :title="getMapSummaryError(record.name)"
                >未识别</span>
                <span v-else class="map-secondary">—</span>
              </template>
              <template v-else-if="column.key === 'downloaded'">
                <div class="map-timestamp" :title="formatMapUploadTime(record.uploaded_at)">
                  <span>{{ formatMapTime(mapSummaries[record.name]?.downloaded_at) }}</span>
                  <span class="map-secondary">{{ record.uploaded_at ? formatMapUploadTime(record.uploaded_at) : '历史地图' }}</span>
                </div>
              </template>
              <template v-else-if="column.key === 'size'">
                <span class="map-secondary map-size">{{ record.size }}</span>
              </template>
              <template v-else-if="column.key === 'action'">
                <a-space :size="2" class="map-catalog-actions">
                  <a-button
                    size="small"
                    type="text"
                    :disabled="!canOpenMapDetail(record.name)"
                    @click="openMapDetail(record.name)"
                    class="!flex !items-center !justify-center"
                    :title="canOpenMapDetail(record.name) ? '查看详情' : '暂无工坊或章节信息'"
                    :aria-label="`查看 ${record.name} 详情`"
                  >
                    <template #icon><file-text-outlined /></template>
                  </a-button>
                  <a-button
                    v-if="getMapSteamURL(record.name)"
                    size="small"
                    type="text"
                    :href="getMapSteamURL(record.name)"
                    target="_blank"
                    rel="noopener noreferrer"
                    title="Steam 创意工坊"
                    :aria-label="`打开 ${record.name} 的 Steam 创意工坊`"
                  >
                    <template #icon><link-outlined /></template>
                  </a-button>
                  <a-button
                    v-if="record.size !== 'unknown'"
                    size="small"
                    type="text"
                    @click="openRenameModal(record.name)"
                    :disabled="removing"
                    class="!flex !items-center !justify-center"
                    title="重命名"
                    :aria-label="`重命名 ${record.name}`"
                  >
                    <template #icon><edit-outlined /></template>
                  </a-button>
                  <a-button
                    v-if="record.size !== 'unknown'"
                    size="small"
                    type="text"
                    :loading="trimmingMaps[record.name]"
                    :disabled="trimmingMaps[record.name] || removing"
                    @click="trimMap(record.name)"
                    class="!flex !items-center !justify-center"
                    title="精简"
                    :aria-label="`精简 ${record.name}`"
                  >
                    <template #icon><compress-outlined /></template>
                  </a-button>
                  <a-button
                    v-if="isAdmin"
                    size="small"
                    type="text"
                    :loading="lockingMaps[record.name]"
                    :disabled="removing || lockingMaps[record.name] || record.missing || Boolean(loadError)"
                    @click="toggleMapLock(record.name)"
                    class="!flex !items-center !justify-center"
                    :title="record.locked ? '解锁地图' : '锁定地图，删除和自动清理时保留'"
                    :aria-label="`${record.locked ? '解锁' : '锁定'} ${record.name}`"
                  >
                    <template #icon><UnlockOutlined v-if="record.locked" /><LockOutlined v-else /></template>
                  </a-button>
                  <a-button
                    size="small"
                    danger
                    type="text"
                    @click="deleteMap(record.name)"
                    :disabled="record.locked || removing || lockingMaps[record.name] || Boolean(loadError)"
                    class="!flex !items-center !justify-center"
                    :title="record.locked ? '地图已锁定，请先解锁' : '删除'"
                    :aria-label="`删除 ${record.name}`"
                  >
                    <template #icon><delete-outlined /></template>
                  </a-button>
                </a-space>
              </template>
            </template>
          </a-table>
          <div v-if="mapCount" class="map-pagination">
            <span>共 {{ mapCount }} 条</span>
            <a-pagination
              :current="currentPage"
              :total="pages.length"
              :page-size="1"
              :show-size-changer="false"
              @change="page = $event"
            />
            <a-select v-model:value="pageSize" :options="pageSizeOptions" aria-label="每页地图数量" />
          </div>
        </div>

        <a-modal
          v-model:open="renameVisible"
          title="重命名地图"
          @ok="submitRenameMap"
          :confirmLoading="renamingMap"
        >
          <div class="space-y-3">
            <div class="text-sm text-gray-500 dark:text-gray-400 break-all">
              当前名称: {{ renameOldName }}
            </div>
            <a-input
              v-model:value="renameNewName"
              placeholder="请输入新的地图名称"
              @pressEnter="submitRenameMap"
            />
            <div class="text-xs text-gray-400 dark:text-gray-500">
              保存时会清理特殊字符，将文件名中的额外句点改成连字符，并自动补齐 .vpk。
            </div>
          </div>
        </a-modal>

        <a-modal
          v-model:open="hotReloadConfigVisible"
          title="热重载地图设置"
          :footer="null"
        >
          <MapHotReloadSetting
            :active="hotReloadConfigVisible"
            context="modal"
            @saved="hotReloadConfigVisible = false"
            @cancel="hotReloadConfigVisible = false"
          />
        </a-modal>

        <a-modal
          v-model:open="detailVisible"
          :title="detailModalTitle"
          :footer="null"
          width="820px"
          wrap-class-name="map-detail-modal"
        >
          <div v-if="detailLoading" class="py-10 text-center text-gray-400">加载中...</div>
          <div v-else class="space-y-5">
            <MapWorkshopInfo
              detailed
              :name="detailMapName"
              :title="detailCampaignTitle || getMapSummaryTitle(detailMapName)"
              :workshop="detailWorkshop"
              :size="maps.find((map) => map.name === detailMapName)?.size"
              :chapter-count="detailCampaigns.reduce((count, campaign) => count + (campaign.Chapters?.length || 0), 0)"
              :preview-failed="isPreviewFailed(detailWorkshop)"
              @image-error="markPreviewFailed"
            />
            <section v-if="detailPackages.length" class="space-y-2">
              <h3 class="font-semibold">依赖关系</h3>
              <ul class="space-y-1">
                <li v-for="item in detailPackages" :key="item.name">
                  <button type="button" class="text-left text-blue-600 hover:underline dark:text-blue-400" @click="openMapDetail(item.name)">
                    {{ item.title }} <span v-if="item.title !== item.name" class="text-xs text-gray-500">{{ item.name }}</span>
                  </button>
                </li>
              </ul>
            </section>
            <a-alert v-if="detailError" type="warning" show-icon :message="detailError" />
            <a-alert v-if="!detailProgressAvailable" type="warning" show-icon message="游玩记录暂不可用" />
            <section v-for="progress in detailProgress" :key="progress.first_map" class="space-y-2">
              <h3 class="font-semibold">{{ progress.title }} · 游玩历史</h3>
              <p v-if="progress.last_completed_at">最近通关 {{ formatMapTime(progress.last_completed_at) }}</p>
              <a-collapse>
                <a-collapse-panel v-for="run in [...(progress.runs ?? [])].reverse()" :key="run.id">
                  <template #header>
                    <span class="mr-2">{{ formatMapTime(run.events[0]?.at) }}</span>
                    <a-tag :color="playStatusColors[run.status]">{{ playStatusLabels[run.status] || run.status }}</a-tag>
                  </template>
                  <ul class="space-y-1">
                    <li v-for="(event, index) in run.events" :key="index">
                      {{ formatMapTime(event.at) }} · {{ event.chapter }} · {{ playEventLabels[event.kind] || event.kind }}
                      <span v-if="event.reason && playReasonLabels[event.reason]"> · {{ playReasonLabels[event.reason] }}</span>
                    </li>
                  </ul>
                </a-collapse-panel>
              </a-collapse>
            </section>
            <a-empty v-if="!detailCampaigns.length" description="未解析到战役章节" />

            <div
              v-for="campaign in detailCampaigns"
              :key="`${campaign.VpkName || detailMapName}-${campaign.Title}`"
              class="overflow-hidden rounded-lg border border-gray-200 bg-white dark:border-slate-700 dark:bg-slate-900/40"
            >
              <div
                v-if="detailCampaigns.length > 1"
                class="border-b border-gray-100 bg-gray-50/70 px-4 py-3 dark:border-slate-700 dark:bg-slate-800/40"
              >
                <div class="break-words text-base font-semibold text-gray-900 dark:text-gray-100">
                  {{ campaign.Title || '未命名战役' }}
                </div>
                <div class="mt-1 break-all text-xs text-gray-500 dark:text-gray-400">
                  {{ campaign.VpkName || detailMapName }}
                </div>
              </div>

              <a-table
                class="map-detail-chapter-table"
                :columns="mapDetailChapterColumns"
                :data-source="campaign.Chapters || []"
                :pagination="false"
                :row-key="(chapter) => chapter.Code || chapter.Title"
                size="small"
                table-layout="fixed"
                :scroll="{ x: 690 }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'title'">
                    <span class="block truncate pr-3" :title="record.Title || '-'">
                      {{ record.Title || '-' }}
                    </span>
                  </template>
                  <template v-else-if="column.key === 'code'">
                    <code
                      class="rounded bg-gray-100 px-1.5 py-0.5 text-xs text-gray-700 dark:bg-slate-800 dark:text-gray-200"
                      >{{ record.Code || '-' }}</code
                    >
                  </template>
                  <template v-else-if="column.key === 'modes'">
                    <div v-if="record.Modes?.length" class="flex min-w-[260px] flex-wrap gap-1">
                      <a-tag
                        v-for="mode in record.Modes"
                        :key="mode"
                        color="default"
                        class="mr-0 map-detail-mode-tag"
                      >
                        {{ mode }}
                      </a-tag>
                    </div>
                    <span v-else class="text-gray-400">-</span>
                  </template>
                </template>
              </a-table>
            </div>
          </div>
        </a-modal>

        <MapGlobalScriptsModal
          v-model:open="globalScriptsVisible"
          :map-name="globalScriptsMapName"
          @updated="handleGlobalScriptsUpdated"
        />

        <MapScriptOverridesModal
          v-model:open="scriptOverridesVisible"
          :map-name="scriptOverridesMapName"
        />
      </a-tab-pane>

      <a-tab-pane key="upload" tab="上传地图">
        <MapUploadPanel @uploaded="loadMaps" />
      </a-tab-pane>

      <a-tab-pane key="download" tab="下载任务">
        <MapDownloadPanel :active="activeTab === 'download'" />
      </a-tab-pane>
      <a-tab-pane v-if="isAdmin" key="sync-allowlist" tab="同步保护">
        <MapSyncProtection />
      </a-tab-pane>
    </a-tabs>
  </div>
</template>

<style scoped>
  .maps-page {
    width: 100%;
    max-width: 1180px;
    margin-inline: auto;
  }

  .maps-list {
    container-type: inline-size;
  }

  .map-catalog-table {
    --map-cover-width: 64px;
    --map-cover-height: 44px;
    --map-cell-padding: 10px;
    --map-row-text-size: 12px;
    --map-title-size: 14px;
    --map-group-border: #aec4e3;
    --map-group-leading-border: #769dd1;
    --map-group-leading-tint: rgb(22 108 235 / 15%);
    --map-group-member-tint: rgb(26 114 238 / 6%);
    --map-group-leading-text: #183d73;
    --map-group-shadow: rgb(58 107 179 / 12%);
  }

  @container (min-width: 74rem) {
    .map-catalog-table {
      --map-cover-width: clamp(76px, 6cqi, 100px);
      --map-cover-height: clamp(51px, 4cqi, 66px);
      --map-cell-padding: clamp(12px, 1cqi, 18px);
      --map-row-text-size: 14px;
      --map-title-size: 16px;
    }
  }

  .map-catalog-table :deep(.ant-table) {
    overflow: hidden;
    border: 1px solid var(--ant-color-border-secondary, #dce2ea);
    border-radius: 8px;
  }

  :global(.dark .map-catalog-table) {
    --map-group-border: #365682;
    --map-group-leading-border: #628bc6;
    --map-group-leading-tint: rgb(69 135 245 / 23%);
    --map-group-member-tint: rgb(69 135 245 / 10%);
    --map-group-leading-text: #c7ddff;
    --map-group-shadow: rgb(0 0 0 / 22%);
  }
  :global(.dark .map-catalog-table .ant-table) { border-color: #334155; }

  .map-catalog-table :deep(.ant-table-thead > tr > th) {
    font-size: var(--map-row-text-size);
    white-space: nowrap;
  }

  .map-catalog-table :deep(.ant-table-thead > tr > th),
  .map-catalog-table :deep(.ant-table-tbody > tr > td) {
    padding: var(--map-cell-padding);
  }

  .map-catalog-table :deep(.ant-table-tbody > tr:last-child > td) {
    border-bottom: 0;
  }

  .map-catalog-table :deep(.ant-table-tbody > .package-group > td) {
    --map-group-row-tint: var(--map-group-member-tint);
    background-image: linear-gradient(var(--map-group-row-tint), var(--map-group-row-tint));
    box-shadow:
      inset var(--map-group-left, 0px) 0 var(--map-group-border),
      inset var(--map-group-right, 0px) 0 var(--map-group-border),
      inset 0 var(--map-group-top, 0px) var(--map-group-leading-border),
      inset 0 var(--map-group-bottom, 0px) var(--map-group-border),
      inset 5px 0 8px -5px var(--map-group-shadow-left, transparent),
      inset -5px 0 8px -5px var(--map-group-shadow-right, transparent),
      inset 0 5px 8px -5px var(--map-group-shadow-top, transparent),
      inset 0 -5px 8px -5px var(--map-group-shadow-bottom, transparent);
  }
  .map-catalog-table :deep(.ant-table-tbody > .package-group > td:first-child) { --map-group-left: 1px; --map-group-shadow-left: var(--map-group-shadow); }
  .map-catalog-table :deep(.ant-table-tbody > .package-group > td:last-child) { --map-group-right: -1px; --map-group-shadow-right: var(--map-group-shadow); }
  .map-catalog-table :deep(.ant-table-tbody > .package-group-start > td) {
    --map-group-top: 1px;
    --map-group-row-tint: var(--map-group-leading-tint);
    --map-group-shadow-top: var(--map-group-shadow);
  }
  .map-catalog-table :deep(.ant-table-tbody > .package-group-start .map-copy strong) { color: var(--map-group-leading-text); }
  .map-catalog-table :deep(.ant-table-tbody > .package-group-end > td) { --map-group-bottom: -1px; --map-group-shadow-bottom: var(--map-group-shadow); }

  .map-pagination {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 10px;
    padding: 12px;
    font-size: 13px;
  }

  .map-warnings {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    margin-top: 6px;
    padding-inline-start: calc(var(--map-cover-width) + 12px);
    font-size: 12px;
  }

  .map-progress,
  .map-timestamp {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 3px;
    min-width: 0;
    font-size: var(--map-row-text-size);
  }

  .map-progress + .map-progress { margin-top: 6px; }
  .map-progress :deep(.ant-tag) { margin: 0; }
  .map-timestamp { white-space: nowrap; }
  .map-size { white-space: nowrap; font-size: var(--map-row-text-size); }
  .map-timestamp > span { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  .map-secondary { color: var(--ant-color-text-secondary, #6b7280); }
  :global(.dark .map-catalog-table .map-secondary) { color: #94a3b8; }

  :deep(.map-catalog-actions) { justify-content: flex-end; }
  :deep(.map-catalog-actions .ant-btn) {
    width: 30px; height: 32px; padding: 0;
    display: inline-flex; align-items: center; justify-content: center;
  }

  .maps-list > * {
    min-width: 0;
  }

  .maps-toolbar :deep(.ant-btn) {
    min-height: 2.5rem;
    height: auto;
    max-width: 100%;
  }

  .maps-toolbar :deep(.ant-input-affix-wrapper) {
    min-height: 2.5rem;
  }

  .maps-toolbar :deep(.ant-btn-group) {
    flex-shrink: 0;
  }

  .map-load-alert :deep(.ant-alert-content) {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .map-load-alert :deep(.ant-alert-message) {
    white-space: normal;
  }

  .map-load-alert :deep(.ant-alert-action .ant-btn) {
    min-height: 2.5rem;
    white-space: normal;
  }

  @media (max-width: 639px) {
    .map-warnings { padding-inline-start: 64px; }

    .map-load-alert {
      flex-wrap: wrap;
      row-gap: 0.75rem;
    }

    .map-load-alert :deep(.ant-alert-action) {
      flex-basis: 100%;
      margin-inline-start: 0;
    }

    .map-load-alert :deep(.ant-alert-action .ant-btn) {
      min-height: 2.5rem;
      min-width: 2.5rem;
      height: auto;
    }

    .map-load-alert :deep(.ant-alert-action .ant-btn) {
      width: 100%;
    }
  }

  @media (pointer: coarse) {
    :deep(.map-catalog-actions .ant-btn) { min-height: 44px; }
  }

  :deep(.clickable-risk-tag) {
    margin-inline-end: 0;
    cursor: pointer;
    font-size: 12px;
    user-select: none;
  }

  :deep(.clickable-risk-tag:focus-visible) {
    outline: 2px solid #1677ff;
    outline-offset: 2px;
  }

  :global(.map-inspection-popover) {
    max-width: min(420px, calc(100vw - 24px));
  }

  :global(.map-inspection-popover .ant-popover-inner) {
    max-width: min(420px, calc(100vw - 24px));
  }

  :global(.map-inspection-list) {
    display: flex;
    max-height: min(420px, 55vh);
    min-width: min(300px, calc(100vw - 64px));
    flex-direction: column;
    gap: 8px;
    overflow-y: auto;
  }

  :global(.map-inspection-item) {
    border-bottom: 1px solid #f0f0f0;
    padding-bottom: 8px;
    overflow-wrap: anywhere;
  }

  :global(.map-inspection-item:last-child) {
    border-bottom: 0;
    padding-bottom: 0;
  }

  :global(.map-inspection-primary) {
    color: #1f2937;
    font-size: 13px;
    font-weight: 600;
    line-height: 1.45;
  }

  :global(.map-inspection-secondary),
  :global(.map-inspection-empty) {
    margin-top: 2px;
    color: #6b7280;
    font-size: 12px;
    line-height: 1.45;
    overflow-wrap: anywhere;
  }

  :global(.dark .map-inspection-item) {
    border-bottom-color: #334155;
  }

  :global(.dark .map-inspection-primary) {
    color: #e2e8f0;
  }

  :global(.dark .map-inspection-secondary),
  :global(.dark .map-inspection-empty) {
    color: #94a3b8;
  }

  :global(.map-detail-modal .ant-modal-body) {
    padding-top: 14px;
  }

  :global(.dark .map-detail-modal) {
    --ant-color-split: #334155;
    --ant-color-border-secondary: #334155;
  }

  @media (max-width: 640px) {
    :global(.map-inspection-list) {
      min-width: 0;
      width: calc(100vw - 64px);
    }
  }

  :deep(.map-detail-chapter-table .ant-table) {
    border-radius: 0;
    background: transparent;
  }

  :deep(.map-detail-chapter-table .ant-table-thead > tr > th) {
    background: transparent;
    color: #4b5563;
    font-size: 12px;
    font-weight: 600;
    padding: 10px 16px;
    border-bottom: 0 !important;
  }

  :deep(.map-detail-chapter-table .ant-table-thead),
  :deep(.map-detail-chapter-table .ant-table-thead > tr) {
    border-bottom: 0 !important;
  }

  :deep(.map-detail-chapter-table .ant-table-thead > tr > th::before) {
    display: none !important;
  }

  :deep(.map-detail-chapter-table .ant-table-tbody > tr > td) {
    padding: 10px 16px;
    border-bottom-color: #f1f5f9;
  }

  :deep(.map-detail-chapter-table .ant-table-tbody > tr:last-child > td) {
    border-bottom: 0;
  }

  :deep(.map-detail-mode-tag) {
    line-height: 20px;
    border-radius: 5px;
  }

  :global(.dark .map-detail-chapter-table .ant-table-thead > tr > th) {
    color: #cbd5e1;
    border-bottom: 0 !important;
  }

  :global(.dark .map-detail-chapter-table .ant-table-thead),
  :global(.dark .map-detail-chapter-table .ant-table-thead > tr) {
    border-bottom: 0 !important;
  }

  :global(.dark .map-detail-chapter-table .ant-table-tbody > tr > td) {
    border-bottom: 1px solid #1e293b !important;
  }

  :global(.dark .map-detail-chapter-table .ant-table-header),
  :global(.dark .map-detail-chapter-table .ant-table-container),
  :global(.dark .map-detail-chapter-table .ant-table-content),
  :global(.dark .map-detail-chapter-table table) {
    border-color: #334155 !important;
  }

</style>
