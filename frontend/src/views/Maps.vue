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
    type LibraryRow,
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
  import { displayAuthor, getWorkshopPreviewURL, getWorkshopSteamURL } from '../utils/mapWorkshop';
  import MapDownloadPanel from '../components/MapDownloadPanel.vue';
  import MapSyncProtection from '../components/MapSyncProtection.vue';
  import MapCloudSync from '../components/MapCloudSync.vue';
  import MapPlayRecord from '../components/MapPlayRecord.vue';
  import { useCurrentMapProgress } from '../utils/useCurrentMapProgress';
  import { message, Modal } from 'ant-design-vue';
  import { comparePackageNames, groupMapPackages } from '../utils/mapPackageGroups';
  import MapLibraryGroup from '../components/MapLibraryGroup.vue';
  import MapFileActions from '../components/MapFileActions.vue';
  import {
    ReloadOutlined,
    ExportOutlined,
    RightOutlined,
    DeleteOutlined,
    ExclamationCircleOutlined,
    SearchOutlined,
    ExpandAltOutlined,
    VerticalAlignMiddleOutlined,
    SettingOutlined,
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
  const maps = lifecycleMaps;
  const fileSize = (item: LocalMap) => item.missing ? '未知' : item.size_label || formatBytes(item.size);
  const totalSize = (files: LocalMap[]) => {
    const bytes = files.reduce((sum, file) => sum + (file.missing ? 0 : file.size), 0);
    return formatBytes(bytes) + (files.some(file => file.missing) ? '（不含缺失文件）' : '');
  };
  const lockedMapCount = computed(() => lifecycleMaps.value.filter((item) => item.locked).length);
  const stateFilter = ref('all');
  const filterOptions = [
    ['all', '全部状态'], ['live', '正在游玩'], ['won', '已通关'], ['unfinished', '未通关'], ['new', '未游玩'], ['locked', '已锁定'],
  ].map(([value, label]) => ({ value, label }));
  const progressFilter = computed(() => ['won', 'unfinished', 'new'].includes(stateFilter.value));
  const folded = ref(new Set<string>());
  const detailTab = ref('about');
  const batchLocking = ref(false);
  const mapSummaries = ref<Record<string, MapSummaryItem>>({});
  const mapSummaryLoading = ref<Record<string, boolean>>({});
  const summaryRequests = new Map<string, number>();
  const summaryCache = new Map<string, { revision: string; at: number }>();
  const summaryAbort = new AbortController();
  let summaryRequestId = 0;
  let summaryDisposed = false;
  const viewActive = ref(true);
  const mapPackages = ref<Record<string, MapPackageRelations>>({});
  const libraryRows = ref<LibraryRow[]>([]);
  const localCoverVersions = computed(() => Object.fromEntries(libraryRows.value.flatMap(row =>
    row.library.local_cover && row.library.thumbnail_version ? [[row.name, row.library.thumbnail_version]] : []
  )) as Record<string, string>);
  const detailRow = computed(() => libraryRows.value.find(row => row.name === detailMapName.value));
  const libraryBusy = ref(false);
  const galleryRevision = ref(0);
  async function refreshWorkshop() {
    const row = detailRow.value;
    if (!row || libraryBusy.value || !isAdmin.value) return;
    libraryBusy.value = true;
    try {
      await api.refreshMapWorkshop(row);
      await loadMapPackages();
      if (detailMapName.value !== row.name) return;
      galleryRevision.value++;
      if (packageError.value) message.warning('工坊已刷新，暂时无法读取关联文件');
      else message.success('已刷新工坊信息');
    } catch (error) {
      message.error(error instanceof Error ? error.message : '地图信息更新失败');
    } finally { libraryBusy.value = false; }
  }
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
      const rows = await api.mapLibrary(request.signal);
      if (request.signal.aborted) return;
      const byId = new Map(rows.map(row => [row.id, row]));
      const items: Record<string, MapPackageRelations> = Object.create(null);
      for (const row of rows) {
        const localDependency = !row.workshop_id && row.library.role === 'dependency';
        items[row.name] = { has_chapters: !localDependency && !!row.library.chapter_count, local_dependency: localDependency };
      }
      for (const row of rows) {
        const main = byId.get(row.library.group_id);
        if (row.library.role !== 'dependency' || !main || main === row) continue;
        items[row.name]!.dependency_of = [{ name: main.name, title: main.library.title }];
        (items[main.name]!.dependencies ??= []).push({ name: row.name, title: row.library.title });
      }
      libraryRows.value = rows;
      mapPackages.value = items;
    } catch {
      if (!request.signal.aborted) packageError.value = true;
    }
  };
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
  const detailDrawerTitle = computed(
    () => detailRow.value?.library.title || detailWorkshop.value?.title || detailCampaignTitle.value || detailMapName.value
  );
  const detailByline = computed(() => {
    const meta = detailRow.value?.library;
    const chapters = meta?.chapter_count || detailCampaigns.value.reduce((n, c) => n + (c.Chapters?.length || 0), 0);
    return [displayAuthor(meta?.author_name || detailWorkshop.value?.author),
      chapters ? `${chapters} 关` : meta?.role === 'dependency' ? '依赖包' : meta?.role === 'shared' ? '共享资源' : '',
      meta?.part && meta.part_total ? `第 ${meta.part} / ${meta.part_total} 卷` : ''].filter(Boolean).join(' · ');
  });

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
  const matchesState = (file: LocalMap): boolean => {
    const summary = mapSummaries.value[file.name];
    const history = summary?.play_progress ?? [];
    const live = currentGame.value?.filename === file.name;
    switch (stateFilter.value) {
      case 'live': return live;
      case 'locked': return file.locked;
      case 'won': return history.some(record => !!record.last_completed_at || record.status === 'completed');
      case 'unfinished': return (live || !!history.length) && !history.some(record => record.last_completed_at || record.status === 'completed');
      case 'new': return !!summary?.chapter_count && summary.play_progress_available !== false && !live && !history.length;
      default: return true;
    }
  };
  const filteredGroups = computed(() => {
    const q = searchQuery.value.trim().toLowerCase();
    return packageGroups.value.filter(group => {
      if (stateFilter.value !== 'all' && !group.some(matchesState)) return false;
      return !q || group.some(map => {
        const summary = mapSummaries.value[map.name];
        return [map.name, map.title, summary?.workshop?.title, summary?.workshop?.author,
          summary?.workshop?.workshop_id, summary?.title, ...(summary?.campaigns ?? [])]
          .some(value => value?.toLowerCase().includes(q));
      });
    });
  });
  const filteredFiles = computed(() => filteredGroups.value.flat());
  const multiGroups = computed(() => filteredGroups.value.filter(group => group.length > 1));
  const anyExpanded = computed(() => multiGroups.value.some(([lead]) => !folded.value.has(lead.name)));
  const toggleAll = () => {
    const close = anyExpanded.value;
    for (const [lead] of multiGroups.value) {
      if (close) folded.value.add(lead.name);
      else folded.value.delete(lead.name);
    }
  };
  const toggleGroup = (name: string) => {
    if (!folded.value.delete(name)) folded.value.add(name);
  };
  const selected = computed(() => new Set(selectedRowKeys.value));
  const selectedFiles = computed(() => maps.value.filter(file => selected.value.has(file.name)));
  const toggleSelection = (names: string[]) => {
    const keys = new Set(selected.value);
    const clear = names.every(name => keys.has(name));
    for (const name of names) {
      if (clear) keys.delete(name);
      else keys.add(name);
    }
    selectedRowKeys.value = [...keys];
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
  const busy = computed(() => removing.value || batchLocking.value || Object.values(lockingMaps.value).some(Boolean));
  const batchLock = async (locked: boolean) => {
    if (!isAdmin.value || busy.value || loadError.value) return;
    const files = selectedFiles.value.filter(file => file.locked !== locked && !file.missing);
    if (!files.length) return;
    batchLocking.value = true;
    const failed: string[] = [];
    try {
      // 逐个校验勾选时的版本，批量结束后只刷新一次完整列表。
      for (const file of files) {
        if (summaryDisposed) return;
        try {
          await api.setMapLocked(file.name, locked, file.revision);
        } catch (error) {
          failed.push(file.name + '：' + String(error));
        }
      }
      if (summaryDisposed) return;
      await loadMaps();
      const result = '已' + (locked ? '锁定 ' : '解锁 ') + (files.length - failed.length) + ' 个文件';
      if (failed.length) Modal.warning({ title: result + '，失败 ' + failed.length + ' 个', content: failed.join('；') });
      else message.success(result);
    } finally {
      batchLocking.value = false;
    }
  };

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

  const openMapDetail = async (name: string, tab = 'about') => {
    if (!canOpenMapDetail(name)) return;

    detailTab.value = tab;
    detailMapName.value = name;
    detailCampaigns.value = [];
    detailProgress.value = [];
    detailHistoryRefreshing.value = false;
    historyError.value = '';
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

  const detailFile = computed(() => maps.value.find(file => file.name === detailMapName.value));
  const detailLive = computed(() => currentGame.value?.filename === detailMapName.value ? currentGame.value : null);
  const detailHistoryRefreshing = ref(false);
  const historyError = ref('');
  const refreshOpenHistory = async () => {
    if (!detailVisible.value || detailLoading.value || detailHistoryRefreshing.value || detailTab.value !== 'history') return;
    const id = detailRequestID;
    detailHistoryRefreshing.value = true;
    try {
      const detail = await api.getMapMissionDetail(detailMapName.value);
      if (id !== detailRequestID) return;
      detailProgressAvailable.value = detail.play_progress_available !== false;
      if (detailProgressAvailable.value) detailProgress.value = detail.play_progress ?? [];
      historyError.value = '';
    } catch (error) {
      if (id === detailRequestID) historyError.value = '刷新游玩记录失败：' + String(error);
    } finally {
      if (id === detailRequestID) detailHistoryRefreshing.value = false;
    }
  };
  watch(detailVisible, open => { if (!open) detailRequestID++; });
  watch(detailTab, () => { void refreshOpenHistory(); });

  const mapDetailChapterColumns = [
    { title: '章节名', dataIndex: 'Title', key: 'title', width: 180 },
    { title: '地图代码', dataIndex: 'Code', key: 'code', width: 150 },
    { title: '模式', key: 'modes', width: 360 },
  ];

  const page = ref(1);
  const pageSize = ref(10);
  const pageSizeOptions = [10, 20, 50, 100].map((size) => ({ value: size, label: `每页 ${size} 条` }));
  const mapCount = computed(() => filteredFiles.value.length);
  const pages = computed(() => {
    const result: typeof filteredGroups.value[] = [];
    let rows: typeof filteredGroups.value = [];
    let count = 0;
    for (const group of filteredGroups.value) {
      if (count && count + group.length > pageSize.value) {
        result.push(rows);
        rows = [];
        count = 0;
      }
      rows.push(group);
      count += group.length;
    }
    if (rows.length) result.push(rows);
    return result;
  });
  const currentPage = computed(() => Math.min(page.value, Math.max(1, pages.value.length)));
  const currentGroups = computed(() => pages.value[currentPage.value - 1] ?? []);
  const currentPageMaps = computed(() => currentGroups.value.flat());
  const pageSelected = computed(() => currentPageMaps.value.filter(map => selected.value.has(map.name)).length);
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
      const signal = AbortSignal.any([summaryAbort.signal, AbortSignal.timeout(10000)]);
      const items = await api.getMapSummaries(uniqueNames, signal);
      if (summaryDisposed) return;
      const currentRevisions = new Map(lifecycleMaps.value.map((item) => [item.name, item.revision]));
      const currentItems = Object.fromEntries(Object.entries(items).filter(([name]) =>
        summaryRequests.get(name) === requestId && revisions.get(name) === currentRevisions.get(name)
      ));
      for (const name of Object.keys(currentItems)) {
        summaryCache.set(name, { revision: revisions.get(name)!, at: Date.now() });
      }
      mapSummaries.value = { ...mapSummaries.value, ...currentItems };
    } catch (e) {
      if (!summaryDisposed) console.error('Failed to load map summaries', e);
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
  const needsSummary = (file: LocalMap) => {
    const cached = summaryCache.get(file.name);
    return !mapSummaryLoading.value[file.name] && (!cached || cached.revision !== file.revision || Date.now() - cached.at >= 15000);
  };
  const currentGame = useCurrentMapProgress(
    computed(() => viewActive.value && activeTab.value === 'local'),
    async () => {
      // 两个请求独立刷新，不让摘要或抽屉的延迟叠加到 RCON 轮询间隔。
      void refreshOpenHistory();
      void loadCurrentPageMapSummaries();
    }
  );
  watch(() => currentGame.value?.filename, (name, previous) => {
    const offPage = [name, previous].filter((item): item is string =>
      !!item && !currentPageMapNames.value.includes(item) && maps.value.some(file => file.name === item));
    if (offPage.length) void loadMapSummaries(offPage);
  });
  const refreshMapList = async () => {
    await loadMaps();
    await loadCurrentPageMapSummaries();
  };
  const loadSearchMapSummaries = () => {
    if (!searchQuery.value.trim() && !progressFilter.value) return;
    const names = maps.value.filter(file => needsSummary(file) && (progressFilter.value ||
      summaryCache.get(file.name)?.revision !== file.revision)).map(file => file.name);
    void loadMapSummaries(names);
  };

  const getMapSummaryTitle = (name: string) => mapSummaries.value[name]?.title || '';
  const getMapSummaryChapterCount = (name: string) => mapSummaries.value[name]?.chapter_count || 0;
  const canOpenMapDetail = (name: string) =>
    getMapSummaryChapterCount(name) > 0 || !!mapSummaries.value[name]?.workshop || !!mapPackages.value[name];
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

  // 浮层挂到 body，避免列表容器裁剪。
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

  watch([searchQuery, stateFilter], () => {
    page.value = 1;
    loadSearchMapSummaries();
  });
  watch(searchQuery, query => {
    if (query.trim()) folded.value.clear();
  });

  watch(maps, (files, previous) => {
    const revisions = new Map(files.map(file => [file.name, file.revision]));
    for (const file of previous) {
      if (file.revision === revisions.get(file.name)) continue;
      summaryCache.delete(file.name);
      summaryRequests.delete(file.name);
      delete mapSummaries.value[file.name];
      delete mapSummaryLoading.value[file.name];
    }
    loadSearchMapSummaries();
    if (maps.value.length) {
      void loadMapPackages();
    } else {
      packageRequest?.abort();
      mapPackages.value = {};
      libraryRows.value = [];
      packageError.value = false;
    }
  });

  watch(currentPageMapNamesKey, () => {
    void loadMapSummaries(currentPageMaps.value.filter(needsSummary).map(file => file.name));
  });

  onMounted(() => {
    loadMaps();
  });
  onActivated(() => { viewActive.value = true; });
  onDeactivated(() => { viewActive.value = false; });
  onBeforeUnmount(() => {
    summaryDisposed = true;
    summaryAbort.abort();
    packageRequest?.abort();
  });

  onUnmounted(() => {
    detailRequestID++;
  });
</script>

<template>
  <div class="maps-page h-full">
    <a-tabs v-model:activeKey="activeTab" class="map-nav" type="line">
      <a-tab-pane key="local" tab="地图管理">
        <div class="maps-list grid min-w-0 gap-4">
          <a-alert v-if="packageError" type="warning" show-icon message="地图包关系暂不可用">
            <template #action><a-button size="small" @click="loadMapPackages">重试</a-button></template>
          </a-alert>
          <a-alert v-if="loadError" class="map-load-alert" type="error" show-icon :message="`加载地图列表失败：${loadError}`" description="当前列表可能不是最新状态，请重新读取后核对。">
            <template #action><a-button size="small" :loading="loading" @click="loadMaps">重试</a-button></template>
          </a-alert>
          <MapRemovalResult v-if="removalFeedback" :feedback="removalFeedback" @close="removalFeedback = null" />
          <div class="maps-toolbar">
            <a-input v-model:value="searchQuery" class="map-search" placeholder="搜索地图、作者或 Workshop ID" aria-label="搜索地图、作者或 Workshop ID" allow-clear>
              <template #prefix><SearchOutlined /></template>
            </a-input>
            <a-select v-model:value="stateFilter" :options="filterOptions" aria-label="筛选游玩状态" class="state-filter" />
            <div class="toolbar-actions">
              <a-button @click="refreshMapList" :loading="loading" title="刷新地图列表">
                <template #icon><ReloadOutlined /></template>刷新
              </a-button>
              <MapQueueButton />
              <a-button-group class="!flex">
                <MapHotReloadButton />
                <a-button v-if="isAdmin" @click="openHotReloadConfig" title="设置热重载指令" aria-label="设置热重载指令">
                  <template #icon><SettingOutlined /></template>
                </a-button>
              </a-button-group>
              <a-button danger @click="confirmClearMaps" :loading="removing" title="清空地图" aria-label="清空地图"
                :disabled="busy || loading || Boolean(loadError) || !maps.length">
                <template #icon><DeleteOutlined /></template>
              </a-button>
            </div>
          </div>
          <div class="library-summary">
            <div class="counts" aria-live="polite">
              <a-checkbox v-if="currentPageMaps.length" :checked="pageSelected === currentPageMaps.length"
                :indeterminate="pageSelected > 0 && pageSelected < currentPageMaps.length"
                title="全选本页文件" aria-label="全选本页文件" @change="toggleSelection(currentPageMapNames)" />
              <span>{{ filteredGroups.length }} 组</span>
              <span>{{ mapCount }} 个文件</span>
              <span class="total-size">{{ totalSize(filteredFiles) }}</span>
              <span title="锁定地图始终保留"><LockOutlined /> 已锁定 {{ filteredFiles.filter(file => file.locked).length }}</span>
              <span title="无上传时间的历史地图不参与自动清理">历史地图 {{ filteredFiles.filter(file => !file.uploaded_at).length }}</span>
            </div>
            <button v-if="multiGroups.length" type="button" @click="toggleAll">
              <VerticalAlignMiddleOutlined v-if="anyExpanded" /><ExpandAltOutlined v-else />
              {{ anyExpanded ? '全部收起' : '全部展开' }}
            </button>
          </div>
          <div v-if="selectedRowKeys.length" class="bulk">
            <span>已选 {{ selectedRowKeys.length }} 个文件 · {{ totalSize(selectedFiles) }}</span>
            <template v-if="isAdmin">
              <a-button type="text" size="small" :disabled="busy || !!loadError || !selectedFiles.some(file => !file.locked && !file.missing)" @click="batchLock(true)"><LockOutlined /> 锁定</a-button>
              <a-button type="text" size="small" :disabled="busy || !!loadError || !selectedFiles.some(file => file.locked && !file.missing)" @click="batchLock(false)"><UnlockOutlined /> 解锁</a-button>
            </template>
            <a-button type="text" size="small" danger :disabled="busy || !!loadError" :loading="removing" @click="batchDeleteMaps"><DeleteOutlined /> 删除选中</a-button>
            <a-button type="text" size="small" @click="selectedRowKeys = []">取消选择</a-button>
          </div>
          <div class="library-rows">
            <a-spin v-if="loading && !maps.length" class="py-10" />
            <a-empty v-else-if="!mapCount && !loadError" :description="maps.length ? '没有匹配的地图' : '暂无地图'">
              <a-button v-if="searchQuery || stateFilter !== 'all'" @click="searchQuery = ''; stateFilter = 'all'">清除筛选</a-button>
            </a-empty>
            <MapLibraryGroup v-for="group in currentGroups" :key="group[0].name" :group="group"
              :summaries="mapSummaries" :packages="mapPackages" :loading="mapSummaryLoading" :current-game="currentGame"
              :folded="folded.has(group[0].name)" :selected="selected" :failed-previews="failedPreviewURLs"
              :can-open="canOpenMapDetail" :has-warnings="hasMapInspectionWarnings" :local-covers="localCoverVersions"
              @fold="toggleGroup(group[0].name)" @select="toggleSelection([$event])" @details="openMapDetail" @image-error="markPreviewFailed">
              <template #actions="{ record, single }">
                <MapFileActions :file="record" :single="single" :admin="isAdmin" :available="canOpenMapDetail(record.name)"
                  :steamURL="getMapSteamURL(record.name)" :removing="removing || batchLocking" :locking="!!lockingMaps[record.name]"
                  :trimming="!!trimmingMaps[record.name]" :load-error="!!loadError" @details="openMapDetail(record.name)"
                  @lock="toggleMapLock(record.name)" @rename="openRenameModal(record.name)" @trim="trimMap(record.name)" @remove="deleteMap(record.name)" />
              </template>
              <template #warnings="{ record }">
                <div
                  v-if="record.locked || record.error || hasMapInspectionWarnings(record.name)"
                  class="map-warnings"
                >
                  <a-tag v-if="record.locked && !isAdmin" color="gold" class="!m-0"><LockOutlined /> 已锁定</a-tag>
                  <span v-if="record.error" class="text-amber-600 dark:text-amber-400">{{ record.error }}</span>
                  <template v-if="hasMapInspectionWarnings(record.name)">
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
              </template>
            </MapLibraryGroup>
          </div>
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

        <a-drawer v-model:open="detailVisible" placement="right" width="min(640px, 100vw)" destroy-on-close
          root-class-name="map-detail-drawer" :body-style="{ padding: '0 20px 20px' }">
          <template #title>
            <div class="library-heading">{{ detailDrawerTitle }}</div>
            <div v-if="detailByline" class="library-byline">{{ detailByline }}</div>
          </template>
          <template #extra>
            <a-button v-if="isAdmin && detailRow?.workshop_id" type="text" class="refresh-workshop" aria-label="刷新工坊数据" title="刷新工坊数据" :loading="libraryBusy" @click="refreshWorkshop">
              <template #icon><ReloadOutlined /></template><span class="refresh-label">刷新工坊数据</span>
            </a-button>
          </template>
          <template v-if="getWorkshopSteamURL(detailWorkshop)" #footer>
            <div class="library-footer">
              <span>{{ detailFile && fileSize(detailFile) }}</span>
              <a-button :href="getWorkshopSteamURL(detailWorkshop)" target="_blank" rel="noopener noreferrer"><template #icon><ExportOutlined /></template>Steam 订阅</a-button>
            </div>
          </template>
          <div v-if="detailLoading" class="py-10 text-center"><a-spin /></div>
          <div v-else class="detail-body space-y-3">
            <a-alert v-if="detailError" type="warning" show-icon :message="detailError" />
            <a-alert v-if="!detailProgressAvailable" type="warning" show-icon message="游玩记录暂不可用" />
            <a-tabs v-model:activeKey="detailTab" class="detail-nav">
              <a-tab-pane key="about" :tab="detailWorkshop ? 'Steam 工坊' : '地图概览'">
                <MapWorkshopInfo
                  :key="galleryRevision"
                  detailed
                  :name="detailMapName"
                  :title="detailCampaignTitle || getMapSummaryTitle(detailMapName)"
                  :workshop="detailWorkshop"
                  :local-cover-version="localCoverVersions[detailMapName]"
                  :size="detailFile && fileSize(detailFile)"
                  :preview-failed="isPreviewFailed(detailWorkshop)"
                  @image-error="markPreviewFailed"
                />
              </a-tab-pane>
              <a-tab-pane key="chapters" tab="战役章节" class="space-y-4">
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
                    :scroll="{ x: 580 }"
                  >
                    <template #bodyCell="{ column, record }">
                      <template v-if="column.key === 'title'">
                        <span class="block break-all pr-3" :title="record.Title || '-'">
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
              </a-tab-pane>
              <a-tab-pane key="history" tab="游玩记录" class="space-y-4">
                <a-alert v-if="historyError" type="warning" show-icon :message="historyError" />
                <MapPlayRecord v-if="detailLive && !detailProgress.some(row => row.first_map.toLowerCase() === detailLive?.firstMap)"
                  :live-index="detailLive.index" :total="detailLive.total" />
                <a-empty v-if="!detailProgress.length && detailProgressAvailable && !detailError" description="暂无游玩记录" />
                <section v-for="progress in detailProgress" :key="progress.first_map" class="space-y-2">
                  <h3 class="font-semibold">{{ progress.title }} · 游玩历史</h3>
                  <MapPlayRecord :progress="progress"
                    :live-index="detailLive?.firstMap === progress.first_map.toLowerCase() ? detailLive?.index : undefined"
                    :total="detailLive?.firstMap === progress.first_map.toLowerCase() ? detailLive?.total : undefined" />
                  <p v-if="progress.last_completed_at">最近通关 {{ formatMapTime(progress.last_completed_at) }}</p>
                  <a-collapse v-if="progress.runs?.length">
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
              </a-tab-pane>
              <a-tab-pane key="files" tab="文件与依赖" class="space-y-4">
                <dl class="library-files">
                  <div><dt>VPK 文件</dt><dd>{{ detailMapName }}</dd></div>
                  <div><dt>最近下载</dt><dd>{{ formatMapTime(mapSummaries[detailMapName]?.downloaded_at || detailWorkshop?.downloaded_at) }}</dd></div>
                  <template v-if="detailFile">
                    <div><dt>导入时间</dt><dd>{{ formatMapUploadTime(detailFile.uploaded_at).replace(/^导入\s*/, '') }}</dd></div>
                    <div><dt>文件大小</dt><dd>{{ fileSize(detailFile) }}</dd></div>
                    <div><dt>锁定状态</dt><dd>{{ detailFile.locked ? '已锁定' : '未锁定' }}</dd></div>
                  </template>
                </dl>
                <section v-if="detailPackages.length" class="space-y-2">
                  <h3 class="font-semibold">{{ detailRow?.library.role === 'dependency' ? '所属主图' : '关联分卷' }}</h3>
                  <ul class="space-y-1">
                    <li v-for="item in detailPackages" :key="item.name">
                      <button type="button" class="library-relation" @click="openMapDetail(item.name)">
                        <span>{{ item.title }}<small v-if="item.title !== item.name">{{ item.name }}</small></span><RightOutlined />
                      </button>
                    </li>
                  </ul>
                </section>
              </a-tab-pane>
            </a-tabs>
          </div>
        </a-drawer>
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
      <a-tab-pane v-if="isAdmin" key="cloud-sync" tab="云同步">
        <MapCloudSync :active="activeTab === 'cloud-sync'" />
      </a-tab-pane>
    </a-tabs>
  </div>
</template>

<style scoped>
  .maps-page {
    --map-muted: #657285; --map-light: #f5f7fa; --map-line: #e4e9ef; --map-blue: #1765d9;
    --map-pale: #edf5ff; --map-amber: #a76417; --map-selected: #e9f2ff;
    min-width: 0;
  }
  :global(.dark .maps-page) {
    --map-muted: #a1adbc; --map-light: #1c2636; --map-line: #343f51; --map-blue: #86b8ff;
    --map-pale: #243b54; --map-amber: #f5b765; --map-selected: #1d3850;
  }
  .map-nav > :deep(.ant-tabs-nav) { margin-bottom: 22px; }
  .map-nav > :deep(.ant-tabs-nav .ant-tabs-tab) { font-size: 15px; color: var(--map-muted); padding: 15px 0 14px; }
  .map-nav > :deep(.ant-tabs-nav .ant-tabs-tab-active) { font-weight: 600; }
  .maps-list { container-type: inline-size; grid-template-columns: minmax(0, 1fr); gap: 13px; }
  .maps-list > *, .library-rows > * { min-width: 0; }
  .maps-toolbar, .toolbar-actions, .library-summary, .counts, .bulk, .map-pagination {
    display: flex; align-items: center; flex-wrap: wrap; gap: 10px;
  }
  .maps-toolbar .map-search { width: clamp(240px, 32%, 390px); height: 38px; }
  .map-search :deep(.ant-input-prefix) { color: var(--map-muted); margin-right: 9px; }
  .state-filter { width: 110px; }
  .state-filter :deep(.ant-select-selector) { min-height: 38px; align-items: center; }
  .toolbar-actions { margin-left: auto; }
  .toolbar-actions :deep(.ant-btn) { min-height: 38px; display: inline-flex; align-items: center; justify-content: center; }
  .library-summary { justify-content: space-between; flex-wrap: nowrap; }
  .library-summary, .map-pagination { font-size: 13px; color: var(--map-muted); }
  .counts { gap: 6px 15px; }
  .library-summary button { cursor: pointer; white-space: nowrap; }
  .library-summary button:hover { color: var(--map-blue); }
  .bulk { background: var(--map-pale); color: var(--map-blue); border-radius: 6px; font-size: 13px; padding: 10px 14px; }
  .bulk > span { margin-right: auto; }
  .library-rows { display: grid; gap: 12px; grid-template-columns: minmax(0, 1fr); }
  .map-pagination { justify-content: flex-end; padding-block: 12px; }
  .map-warnings { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; font-size: 12px; }
  .map-warnings:not(:empty) { margin-top: 5px; }
  @container (max-width: 900px) {
    .maps-toolbar .map-search { flex: 1; min-width: 160px; }
    .toolbar-actions { gap: 7px; }
    .toolbar-actions :deep(.ant-btn) { padding-inline: 9px; font-size: 13px; }
  }
  @container (max-width: 700px) {
    .toolbar-actions { width: 100%; margin: 0; }
    .toolbar-actions :deep(.ant-btn-group) { margin-left: auto; }
    .library-summary, .counts { font-size: 12px; gap: 5px 9px; }
    .total-size { display: none; }
    .map-pagination { justify-content: center; }
    .toolbar-actions :deep(.ant-btn) { padding-inline: 5px; }
  }
  @container (max-width: 370px) {
    .toolbar-actions { justify-content: space-between; gap: 4px; }
    .toolbar-actions :deep(.ant-btn) { font-size: 12px; padding-inline: 4px; }
    .toolbar-actions :deep(.ant-btn > .anticon + span) { margin-left: 4px; }
    .toolbar-actions :deep(.ant-btn-icon-only) { width: 28px; }
    .toolbar-actions :deep(.ant-btn-group) { margin-left: 0; }
    .toolbar-actions > .ant-btn:first-child :deep(span:not(.anticon)) { display: none; }
    .toolbar-actions > .ant-btn:first-child { width: 30px; }
  }
  @media (max-width: 640px) {
    .map-nav > :deep(.ant-tabs-nav) { margin-bottom: 14px; }
    .map-nav > :deep(.ant-tabs-nav .ant-tabs-tab), .detail-nav :deep(.ant-tabs-tab) { font-size: 13px; }
    .map-nav > :deep(.ant-tabs-nav .ant-tabs-tab + .ant-tabs-tab), .detail-nav :deep(.ant-tabs-tab + .ant-tabs-tab) { margin-left: 14px; }
    :global(.map-detail-drawer .ant-drawer-body) { padding: 12px 14px; }
  }
  .detail-body, :global(.map-detail-drawer .ant-drawer-title) { overflow-wrap: anywhere; }
  .library-heading { font-size: 18px; line-height: 1.4; font-weight: 600; overflow-wrap: anywhere; }
  .library-byline, .library-footer, .library-files dt, .library-relation small { color: var(--ant-color-text-secondary, #758399); font-weight: 400; font-size: 13px; }
  .library-byline { margin-top: 4px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .library-footer, .library-files > div, .library-relation { display: flex; align-items: center; justify-content: space-between; gap: 14px; }
  .library-footer { padding: 4px 0; }
  .library-files > div { padding: 12px 0; border-bottom: 1px solid rgba(148,163,184,.22); }
  .library-files dt { flex: none; }
  .library-files dd { margin: 0; text-align: right; }
  .library-relation { width: 100%; text-align: left; padding: 10px 12px; border-radius: 6px; color: #2678e7; background: rgba(34,115,235,.055); }
  .library-relation:hover { background: rgba(34,115,235,.11); }
  .library-relation small { display: block; margin-top: 3px; }
  .detail-nav :deep(.ant-tabs-nav-list) { width: 100%; justify-content: space-between; }
  .detail-nav :deep(.ant-tabs-tab + .ant-tabs-tab) { margin-left: 8px; }
  @media (max-width: 520px) {
    .refresh-label { display: none; }
    .refresh-workshop { padding-inline: 8px; }
    .library-heading { font-size: 16px; }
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
