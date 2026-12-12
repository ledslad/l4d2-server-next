<script setup lang="ts">
  import { formatMapTime } from '../utils/mapPlayProgress';
  import { computed, h, onBeforeUnmount, reactive, ref, watch } from 'vue';
  import { message, Modal } from 'ant-design-vue';
  import type { TablePaginationConfig } from 'ant-design-vue';
  import {
    CloseCircleOutlined,
    DeleteOutlined,
    DownloadOutlined,
    ExclamationCircleOutlined,
    FileTextOutlined,
    InfoCircleOutlined,
    PlusOutlined,
    ReloadOutlined,
    SearchOutlined,
    SettingOutlined,
  } from '@ant-design/icons-vue';
  import {
    api,
    type DownloadTask,
    type DownloadLinkParseResult,
    type ParsedDownloadItem,
  } from '../services/api';
  import { useAuthStore } from '../stores/auth';
  import { copyToClipboard } from '../utils/clipboard';
  import SteamCDNSetting from './settings/SteamCDNSetting.vue';
  import MapImportRejectionDetails from './MapImportRejectionDetails.vue';
  import './mapTaskPanels.css';

  const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true });
  const authStore = useAuthStore();
  const isAdmin = computed(() => authStore.isAdmin);
  const downloadTasks = ref<DownloadTask[]>([]);
  const tasksLoading = ref(false);
  const tasksError = ref('');
  const detailsTaskId = ref<string | null>(null);
  const detailsTask = computed(() => downloadTasks.value.find((task) => task.id === detailsTaskId.value));
  let tasksRequestId = 0;
  let tasksRequestPending = false;
  let tasksRefreshPending = false;
  let parseRequestId = 0;
  let disposed = false;

  const newTaskUrl = ref('');
  const addingTask = ref(false);
  const addTaskVisible = ref(false);
  const linkParseVisible = ref(false);
  const linkUrl = ref('');
  const linkParsing = ref(false);
  const linkAddingSelected = ref(false);
  const linkResult = ref<DownloadLinkParseResult | null>(null);
  const addingParsedItems = ref<Record<string, boolean>>({});
  const addedParsedItems = ref<Record<string, boolean>>({});
  const selectedParsedItemKeys = ref<string[]>([]);
  const downloadConfigVisible = ref(false);
  let downloadRefreshInterval: number | null = null;

  const hasAddingParsedItems = computed(() => Object.values(addingParsedItems.value).some(Boolean));

  const loadDownloadTasks = async () => {
    if (tasksRequestPending) {
      tasksRefreshPending = true;
      return;
    }
    tasksRequestPending = true;
    const requestId = ++tasksRequestId;
    tasksLoading.value = downloadTasks.value.length === 0;
    try {
      const tasks = await api.getDownloadTasks();
      if (disposed || requestId !== tasksRequestId || !props.active) return;
      const knownIDs = new Set(downloadTasks.value.map((task) => task.id));
      if (tasks.some((task) => !knownIDs.has(task.id))) {
        taskPaginationConfig.current = 1;
      }
      downloadTasks.value = tasks;
      tasksError.value = '';
    } catch (e: any) {
      if (disposed || requestId !== tasksRequestId || !props.active) return;
      tasksError.value = '加载下载任务失败: ' + e.message;
    } finally {
      tasksRequestPending = false;
      if (!disposed && requestId === tasksRequestId) tasksLoading.value = false;
      if (tasksRefreshPending && !disposed && props.active) {
        tasksRefreshPending = false;
        void loadDownloadTasks();
      }
    }
  };

  const addDownloadTask = async () => {
    if (!newTaskUrl.value.trim() || addingTask.value) return;
    addingTask.value = true;
    try {
      await api.addDownloadTask(newTaskUrl.value.trim());
      newTaskUrl.value = '';
      message.success('下载任务已添加');
      loadDownloadTasks();
      addTaskVisible.value = false;
    } catch (e: any) {
      message.error('添加任务失败: ' + e.message);
    } finally {
      addingTask.value = false;
    }
  };

  const parsedItems = computed(() => linkResult.value?.items || []);

  const getParsedItemKey = (item: ParsedDownloadItem | Record<string, any>) => {
    return String(item.id || item.file_url || item.filename || item.title || '');
  };

  const getParsedDownloadFilename = (item: ParsedDownloadItem | Record<string, any>) => {
    return String(item.filename || item.title || item.id || 'downloaded_file').trim();
  };

  const isParsedItemAdded = (item: ParsedDownloadItem | Record<string, any>) => {
    return !!addedParsedItems.value[getParsedItemKey(item)];
  };

  const sourceTypeLabel = computed(() => {
    if (!linkResult.value) return '';
    if (linkResult.value.source_type === 'workshop') return 'Steam 工坊';
    if (linkResult.value.source_type === 'qq_flash_transfer') return 'QQ 闪传';
    return linkResult.value.source_type;
  });

  const selectedPendingParsedItems = computed(() => {
    const selected = new Set(selectedParsedItemKeys.value);
    return parsedItems.value.filter(
      (item) => selected.has(getParsedItemKey(item)) && item.supported && !isParsedItemAdded(item)
    );
  });

  const parsedRowSelection = computed(() => ({
    selectedRowKeys: selectedParsedItemKeys.value,
    onChange: (keys: any[]) => {
      selectedParsedItemKeys.value = keys.map(String);
    },
    getCheckboxProps: (record: ParsedDownloadItem | Record<string, any>) => ({
      disabled: !record.supported || isParsedItemAdded(record),
    }),
  }));

  const formatParsedFileSize = (size: string | number) => {
    if (typeof size === 'string' && size.trim() && !/^\d+(\.\d+)?$/.test(size.trim())) {
      return size.trim();
    }
    const bytes = Number(size);
    if (!Number.isFinite(bytes) || bytes <= 0) return '未知大小';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(2)} KB`;
    if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
    return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  };

  const parseDownloadLink = async () => {
    if (linkParsing.value || linkAddingSelected.value || hasAddingParsedItems.value) return;
    const link = linkUrl.value.trim();
    if (!link) {
      message.error('请输入要解析的链接或工坊 ID');
      return;
    }

    linkParsing.value = true;
    const requestId = ++parseRequestId;
    linkResult.value = null;
    selectedParsedItemKeys.value = [];
    addedParsedItems.value = {};
    addingParsedItems.value = {};
    try {
      const result = await api.parseDownloadLink(link);
      if (disposed || requestId !== parseRequestId) return;
      linkResult.value = result;
      selectedParsedItemKeys.value = result.items
        .filter((item) => item.supported)
        .map((item) => getParsedItemKey(item));
      message.success(`解析成功，共 ${result.items.length} 个文件`);
    } catch (e: any) {
      if (!disposed && requestId === parseRequestId) message.error('解析失败: ' + e.message);
    } finally {
      if (!disposed && requestId === parseRequestId) linkParsing.value = false;
    }
  };

  const openLinkParseModal = () => {
    linkParseVisible.value = true;
  };

  const openDownloadConfig = () => {
    if (!isAdmin.value) return;
    downloadConfigVisible.value = true;
  };

  const addParsedDownload = async (
    item: ParsedDownloadItem | Record<string, any>,
    refresh = true
  ) => {
    if (!item.supported) {
      message.error(item.disabled_reason || '该文件类型暂不支持加入地图下载任务');
      return false;
    }
    if (!item.file_url) {
      message.error('该条目没有可用下载链接');
      return false;
    }

    const itemID = getParsedItemKey(item);
    if (
      isParsedItemAdded(item) ||
      addingParsedItems.value[itemID] ||
      (refresh && linkAddingSelected.value)
    ) return false;
    addingParsedItems.value = { ...addingParsedItems.value, [itemID]: true };
    try {
      const workshopMeta = linkResult.value?.source_type === 'workshop'
        ? {
            workshop_id: String(item.id || ''),
            title: String(item.title || ''),
            author: String(item.author || ''),
            description: String(item.description || ''),
            preview_url: String(item.preview_url || ''),
            file_url: String(item.file_url || ''),
            time_updated: String(item.time_updated || ''),
          }
        : undefined;
      await api.addDownloadTask(
        item.file_url,
        getParsedDownloadFilename(item),
        item.referer,
        workshopMeta
      );
      addedParsedItems.value = { ...addedParsedItems.value, [itemID]: true };
      if (refresh) {
        message.success(`${getParsedDownloadFilename(item)} 已添加到下载任务`);
        loadDownloadTasks();
      }
      return true;
    } catch (e: any) {
      if (refresh) {
        message.error('添加下载任务失败: ' + e.message);
      }
      return false;
    } finally {
      addingParsedItems.value = { ...addingParsedItems.value, [itemID]: false };
    }
  };

  const downloadSelectedParsedItems = async () => {
    if (linkAddingSelected.value || hasAddingParsedItems.value || linkParsing.value) return;
    const pendingItems = selectedPendingParsedItems.value;
    if (pendingItems.length === 0) {
      message.warning('没有可添加的选中文件');
      return;
    }

    linkAddingSelected.value = true;
    let successCount = 0;
    let failCount = 0;
    try {
      for (const item of pendingItems) {
        const ok = await addParsedDownload(item, false);
        if (ok) {
          successCount++;
          void loadDownloadTasks();
        } else {
          failCount++;
        }
      }

      if (successCount > 0) {
        message.success(`已添加 ${successCount} 个下载任务`);
        loadDownloadTasks();
      }
      if (failCount > 0) {
        message.warning(`${failCount} 个任务添加失败`);
      }
      if (successCount > 0 && failCount === 0) {
        linkParseVisible.value = false;
      }
    } finally {
      linkAddingSelected.value = false;
    }
  };

  const cancelTask = async (id: string) => {
    try {
      await api.cancelDownloadTask(id);
      message.success('任务已取消');
      loadDownloadTasks();
    } catch (e: any) {
      message.error('取消任务失败: ' + e.message);
    }
  };

  const restartTask = async (id: string) => {
    try {
      await api.restartDownloadTask(id);
      message.success('任务已重启');
      loadDownloadTasks();
    } catch (e: any) {
      message.error('重启任务失败: ' + e.message);
    }
  };

  const clearDownloadTasks = async () => {
    Modal.confirm({
      title: '确定要清空所有下载记录吗？',
      icon: () => h(ExclamationCircleOutlined),
      onOk: async () => {
        try {
          await api.clearDownloadTasks();
          message.success('记录已清空');
          loadDownloadTasks();
        } catch (e: any) {
          message.error('清空任务失败: ' + e.message);
        }
      },
    });
  };

  const taskColumns = [
    { title: '地图 / 文件', key: 'filename', className: 'download-file-cell' },
    { title: '状态', key: 'status', width: 184, className: 'download-status-cell' },
    { title: '任务时间', key: 'time', width: 184, className: 'download-time-cell' },
    { title: '操作', key: 'action', width: 120, align: 'right' as const, className: 'download-action-cell' },
  ];

  const taskStatuses = {
    0: { label: '等待下载', color: 'default' },
    1: { label: '下载中', color: 'processing' },
    2: { label: '已完成', color: 'success' },
    3: { label: '失败', color: 'error' },
  } satisfies Record<DownloadTask['status'], { label: string; color: string }>;

  const taskCounts = computed(() => {
    const counts = { 0: 0, 1: 0, 2: 0, 3: 0 };
    for (const task of downloadTasks.value) counts[task.status]++;
    return counts;
  });

  const parsedLinkColumns = [
    { title: '预览', key: 'preview', width: 84 },
    { title: '文件', key: 'info' },
    { title: '大小', key: 'size', width: 120 },
    { title: '状态', key: 'support', width: 150 },
    { title: '操作', key: 'action', width: 110 },
  ];

  const getFileNameFromUrl = (url: string) => {
    if (!url) return 'Unknown';
    try {
      const parts = url.split('/');
      const lastPart = parts[parts.length - 1];
      if (!lastPart) return 'Unknown';
      const filename = lastPart.split('?')[0];
      return filename ? decodeURIComponent(filename) : filename;
    } catch {
      return 'Unknown';
    }
  };

  const getTaskFilename = (task: DownloadTask) => (task.installedFiles?.length === 1 ? task.installedFiles[0] : task.filename)
    || getFileNameFromUrl(task.url);

  const getTaskTitle = (task: DownloadTask) => task.title || getTaskFilename(task);

  const getTaskStatus = (task: DownloadTask) => taskStatuses[task.status] ?? taskStatuses[0];

  const detailInstalledFiles = computed(() => {
    const files = detailsTask.value?.installedFiles ?? [];
    return files.length === 1 && files[0] === detailsTask.value?.filename ? [] : files;
  });

  const taskRows = computed(() => downloadTasks.value.map((task) => {
    const filename = getTaskFilename(task);
    const title = task.title || filename;
    const installedCount = task.installedFiles?.length ?? 0;
    return {
      ...task,
      displayTitle: title,
      displayFile: installedCount > 1 ? `${installedCount} 个安装文件` : (filename === title ? '' : filename),
      displayStatus: getTaskStatus(task),
    };
  }));

  const copyTaskUrl = async (url: string) => {
    if (await copyToClipboard(url)) message.success('已复制来源链接');
    else message.error('复制失败，请选中链接手动复制');
  };

  const taskPaginationConfig = reactive<TablePaginationConfig>({
    current: 1,
    pageSize: 10,
    showSizeChanger: true,
    pageSizeOptions: ['10', '20', '50', '100'],
    showTotal: (total: number) => `共 ${total} 条`,
    locale: { items_per_page: '条 / 页', prev_page: '上一页', next_page: '下一页' },
  });

  const handleTaskTableChange = (pag: TablePaginationConfig) => {
    taskPaginationConfig.current = pag.current;
    taskPaginationConfig.pageSize = pag.pageSize;
  };

  const startPolling = () => {
    if (downloadRefreshInterval !== null) return;
    void loadDownloadTasks();
    downloadRefreshInterval = window.setInterval(() => void loadDownloadTasks(), 3000);
  };

  const stopPolling = () => {
    if (downloadRefreshInterval !== null) {
      clearInterval(downloadRefreshInterval);
      downloadRefreshInterval = null;
    }
    tasksRequestId++;
    tasksRefreshPending = false;
    tasksLoading.value = false;
  };

  watch(() => props.active, (active) => active ? startPolling() : stopPolling(), { immediate: true });

  onBeforeUnmount(() => {
    disposed = true;
    parseRequestId++;
    stopPolling();
  });
</script>

<template>
  <div>
    <div class="map-task-panel download-panel">
      <div class="task-toolbar mb-4">
        <a-button type="primary" @click="addTaskVisible = true">
          <template #icon><PlusOutlined /></template>
          添加任务
        </a-button>
        <a-button @click="openLinkParseModal">
          <template #icon><SearchOutlined /></template>
          解析链接
        </a-button>
        <a-button
          v-if="isAdmin"
          class="download-settings ml-auto"
          @click="openDownloadConfig"
          title="下载设置"
          aria-label="下载设置"
        >
          <template #icon><SettingOutlined /></template>
          <span>下载设置</span>
        </a-button>
      </div>

      <a-alert v-if="tasksError" :message="tasksError" type="error" show-icon class="mb-3 wrap-anywhere" />

      <div v-if="downloadTasks.length" class="download-summary mb-3">
        <div class="task-summary">
          <span><DownloadOutlined /> 全部 <b>{{ downloadTasks.length }}</b></span>
          <span v-for="(status, key) in taskStatuses" :key="key">
            {{ status.label }} <b :class="{ 'has-errors': status.color === 'error' && taskCounts[key] }">{{ taskCounts[key] }}</b>
          </span>
        </div>
        <a-button size="small" danger type="text" @click="clearDownloadTasks">
          <template #icon><DeleteOutlined /></template>
          清空记录
        </a-button>
      </div>

      <div class="download-list">
        <a-table
          class="download-table"
          :columns="taskColumns"
          :dataSource="taskRows"
          :loading="tasksLoading"
          :pagination="taskPaginationConfig"
          @change="handleTaskTableChange"
          row-key="id"
          size="small"
          table-layout="fixed"
        >
          <template #emptyText>
            <div v-if="!tasksLoading && !tasksError" class="task-empty">
              <DownloadOutlined />
              暂无下载任务
            </div>
          </template>
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'filename'">
              <div class="download-title line-clamp-2 wrap-anywhere font-semibold leading-5" :title="record.displayTitle">
                {{ record.displayTitle }}
              </div>
              <div
                v-if="record.displayFile || record.formattedSize"
                class="task-meta"
              >
                <span v-if="record.displayFile" class="wrap-anywhere" :title="record.displayFile">
                  {{ record.displayFile }}
                </span>
                <span v-if="record.formattedSize" class="shrink-0 tabular-nums">{{ record.formattedSize }}</span>
              </div>
              <div v-if="record.status === 3" class="mt-1 line-clamp-2 wrap-anywhere text-xs text-red-700 dark:text-red-300">
                {{ record.import_rejection?.violations?.length ? '导入风险检查未通过' : record.message || '下载失败' }}
              </div>
            </template>
            <template v-else-if="column.key === 'status'">
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <a-tag class="!m-0" :bordered="false" :color="record.displayStatus.color">{{ record.displayStatus.label }}</a-tag>
                <span v-if="record.status === 1" class="whitespace-nowrap text-xs tabular-nums text-gray-500 dark:text-gray-400">
                  {{ record.formattedSpeed || '0 B/s' }}
                </span>
              </div>
              <div v-if="record.status === 1" class="flex min-w-[96px] items-center gap-2">
                <a-progress
                  class="min-w-0 flex-1"
                  :percent="record.progress || 0"
                  size="small"
                  :show-info="false"
                  status="active"
                  :aria-label="'下载进度 ' + (record.progress || 0).toFixed(1) + '%'"
                />
                <span class="text-xs tabular-nums">{{ (record.progress || 0).toFixed(1) }}%</span>
              </div>
            </template>
            <template v-else-if="column.key === 'time'">
              <div class="download-timestamps text-xs tabular-nums">
                <span class="text-gray-500 dark:text-gray-400">提交</span>
                <span>{{ formatMapTime(record.createdAt) }}</span>
                <template v-if="record.status === 2">
                  <span class="text-gray-500 dark:text-gray-400">完成</span>
                  <span>{{ formatMapTime(record.completedAt) }}</span>
                </template>
              </div>
            </template>
            <template v-else-if="column.key === 'action'">
              <div class="flex justify-end">
                <a-button
                  v-if="record.status === 0 || record.status === 1"
                  type="text"
                  size="small"
                  danger
                  @click="cancelTask(record.id)"
                  title="取消任务"
                  aria-label="取消任务"
                >
                  <template #icon><close-circle-outlined /></template>
                </a-button>
                <a-button
                  v-if="record.status === 3"
                  type="text"
                  size="small"
                  @click="restartTask(record.id)"
                  title="重试任务"
                  aria-label="重试任务"
                >
                  <template #icon><reload-outlined /></template>
                </a-button>
                <a-button
                  type="link"
                  size="small"
                  title="任务详情"
                  aria-label="任务详情"
                  @click="detailsTaskId = record.id"
                >
                  <template #icon><info-circle-outlined /></template>
                  <span class="download-details-label">详情</span>
                </a-button>
              </div>
            </template>
          </template>
        </a-table>
      </div>
    </div>

    <a-modal
      :open="!!detailsTask"
      title="下载任务详情"
      width="min(560px, calc(100vw - 24px))"
      :footer="null"
      @cancel="detailsTaskId = null"
    >
      <div v-if="detailsTask" class="space-y-4">
        <div class="flex flex-wrap items-start gap-2">
          <div class="min-w-0 flex-1 wrap-anywhere font-semibold">{{ getTaskTitle(detailsTask) }}</div>
          <a-tag class="mr-0" :color="getTaskStatus(detailsTask).color">{{ getTaskStatus(detailsTask).label }}</a-tag>
        </div>
        <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 break-words [&>dt]:text-gray-500 dark:[&>dt]:text-gray-400 [&>dd]:m-0">
          <dt>任务文件</dt>
          <dd>{{ detailsTask.filename || getFileNameFromUrl(detailsTask.url) }}</dd>
          <template v-if="detailInstalledFiles.length">
            <dt>安装文件</dt>
            <dd>
              <ul class="m-0 list-none p-0">
                <li v-for="file in detailInstalledFiles" :key="file">{{ file }}</li>
              </ul>
            </dd>
          </template>
          <dt>大小</dt>
          <dd>{{ detailsTask.formattedSize || '未知大小' }}</dd>
          <dt>提交时间</dt>
          <dd>{{ formatMapTime(detailsTask.createdAt) }}</dd>
          <template v-if="detailsTask.status === 2">
            <dt>完成时间</dt>
            <dd>{{ formatMapTime(detailsTask.completedAt) }}</dd>
          </template>
        </dl>
        <div v-if="detailsTask.url" class="rounded-lg bg-gray-50 p-3 dark:bg-gray-800">
          <div class="mb-1 flex items-center justify-between gap-2">
            <span class="font-medium">来源链接</span>
            <a-button size="small" type="link" @click="copyTaskUrl(detailsTask.url)">复制链接</a-button>
          </div>
          <div class="wrap-anywhere text-xs text-gray-600 dark:text-gray-300">{{ detailsTask.url }}</div>
        </div>
        <template v-if="detailsTask.status === 3">
          <MapImportRejectionDetails
            v-if="detailsTask.import_rejection?.violations?.length"
            :violations="detailsTask.import_rejection.violations"
          />
          <a-alert v-else :message="detailsTask.message || '下载失败'" type="error" show-icon class="wrap-anywhere" />
        </template>
      </div>
    </a-modal>

    <a-modal
      v-model:open="addTaskVisible"
      title="添加下载任务"
      width="min(520px, 95vw)"
      @ok="addDownloadTask"
      :confirmLoading="addingTask"
    >
      <a-textarea
        v-model:value="newTaskUrl"
        placeholder="请输入下载链接，支持多个链接（每行一个或空格分隔）
支持 .vpk, .zip, .rar, .7z 格式"
        :rows="6"
      />
    </a-modal>

    <a-modal
      v-model:open="downloadConfigVisible"
      title="下载设置"
      :width="520"
      :footer="null"
      wrap-class-name="download-config-modal"
    >
      <SteamCDNSetting
        :active="downloadConfigVisible"
        context="modal"
        @saved="downloadConfigVisible = false"
        @cancel="downloadConfigVisible = false"
      />
    </a-modal>

    <a-modal v-model:open="linkParseVisible" title="解析链接" width="min(920px, 95vw)" :footer="null">
      <div class="space-y-4">
        <a-input-search
          v-model:value="linkUrl"
          placeholder="粘贴 Steam 工坊链接、合集链接、工坊 ID 或 QQ 闪传链接"
          enter-button="解析"
          :loading="linkParsing"
          :disabled="linkParsing || linkAddingSelected || hasAddingParsedItems"
          @search="parseDownloadLink"
        />

        <div v-if="linkResult" class="space-y-3">
          <div class="flex flex-col md:flex-row md:items-center justify-between gap-3">
            <div class="text-sm text-gray-600 dark:text-gray-400">
              解析到 {{ parsedItems.length }} 个文件
              <span class="ml-2 text-xs text-gray-400">
                来源: {{ sourceTypeLabel }} · ID: {{ linkResult.source_id }}
              </span>
            </div>
            <a-button
              type="primary"
              :loading="linkAddingSelected"
              :disabled="selectedPendingParsedItems.length === 0 || hasAddingParsedItems || linkParsing"
              @click="downloadSelectedParsedItems"
              class="!flex !items-center !justify-center"
            >
              <template #icon><download-outlined /></template>
              添加选中
            </a-button>
          </div>

          <a-table
            :columns="parsedLinkColumns"
            :dataSource="parsedItems"
            :pagination="{ pageSize: 8, showSizeChanger: false }"
            :rowKey="(record: any) => getParsedItemKey(record)"
            :row-selection="parsedRowSelection"
            size="small"
            :scroll="{ x: 720 }"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'preview'">
                <div
                  class="w-14 h-14 rounded border border-gray-200 dark:border-gray-700 overflow-hidden bg-gray-50 dark:bg-gray-800 flex items-center justify-center"
                >
                  <img
                    v-if="record.preview_url"
                    :src="record.preview_url"
                    :alt="record.title"
                    class="w-full h-full object-cover"
                    loading="lazy"
                  />
                  <file-text-outlined v-else class="text-xl text-gray-400" />
                </div>
              </template>
              <template v-else-if="column.key === 'info'">
                <div class="min-w-[260px]">
                  <div class="font-medium text-sm break-words dark:text-gray-100">
                    {{ record.title || record.filename || record.id }}
                  </div>
                  <div class="text-xs text-gray-500 dark:text-gray-400 mt-1">
                    {{ record.filename }}
                  </div>
                </div>
              </template>
              <template v-else-if="column.key === 'size'">
                <a-tag>{{ formatParsedFileSize(record.file_size) }}</a-tag>
              </template>
              <template v-else-if="column.key === 'support'">
                <a-tag v-if="record.supported" color="success" class="mr-0">可添加</a-tag>
                <a-tag v-else color="default" class="mr-0">
                  {{ record.disabled_reason || '不支持' }}
                </a-tag>
              </template>
              <template v-else-if="column.key === 'action'">
                <a-button
                  size="small"
                  type="primary"
                  :loading="addingParsedItems[getParsedItemKey(record)]"
                  :disabled="!record.supported || isParsedItemAdded(record) || linkAddingSelected || linkParsing"
                  @click="addParsedDownload(record)"
                  class="!flex !items-center !justify-center"
                >
                  <template #icon><download-outlined /></template>
                  {{ isParsedItemAdded(record) ? '已添加' : '添加' }}
                </a-button>
              </template>
            </template>
          </a-table>
        </div>
      </div>
    </a-modal>
  </div>
</template>

<style scoped>
  .download-summary {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 6px;
  }

  .download-summary .task-summary .has-errors { color: var(--task-error); }
  .download-summary .ant-btn { margin-left: auto; height: 30px; }

  .download-table :deep(.ant-table-thead > tr > th) {
    background: var(--task-soft);
    color: var(--task-muted);
    font-size: 13px;
    font-weight: 500;
  }

  .download-table :deep(.ant-table-container) {
    overflow: hidden;
    border: 1px solid var(--task-line);
    border-radius: 8px;
  }

  .download-table :deep(.ant-table-small .ant-table-thead > tr > th.ant-table-cell),
  .download-table :deep(.ant-table-small .ant-table-tbody > tr > td.ant-table-cell) {
    padding: 12px 14px;
    border-color: var(--task-line);
  }

  .download-table :deep(.download-action-cell .ant-btn) { height: 32px; min-width: 30px; }

  .download-table :deep(.ant-table-tbody > tr:last-child > td) {
    border-bottom: 0;
  }

  .download-timestamps {
    display: grid;
    grid-template-columns: auto auto;
    justify-content: start;
    gap: 2px 8px;
    white-space: nowrap;
  }

  @container (max-width: 740px) {
    .download-table :deep(table),
    .download-table :deep(tbody) {
      display: block;
    }

    .download-table :deep(colgroup) {
      display: none;
    }

    .download-table :deep(thead) {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }

    .download-table :deep(.ant-table-row) {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      grid-template-areas: 'file status' 'time action';
      align-items: center;
      column-gap: 8px;
      padding: 10px;
      border-bottom: 1px solid var(--task-line);
    }

    .download-table :deep(.ant-table-row:last-child) {
      border-bottom: 0;
    }

    .download-table :deep(.ant-table-small .ant-table-tbody > tr.ant-table-row > td.ant-table-cell) {
      display: block;
      min-width: 0;
      padding: 2px 0;
      border-bottom: 0;
    }

    .download-table :deep(.download-file-cell) { grid-area: file; }
    .download-table :deep(.ant-table-measure-row) { display: none; }
    .download-table :deep(.download-status-cell) {
      grid-area: status;
      max-width: 112px;
      justify-self: end;
    }
    .download-table :deep(.download-time-cell) { grid-area: time; }
    .download-table :deep(.download-action-cell) { grid-area: action; }

    .download-table :deep(.download-status-cell > :first-child) {
      justify-content: flex-end;
    }

    .download-table :deep(.ant-table-placeholder td) {
      display: block;
    }

    .download-title {
      -webkit-line-clamp: 3;
    }
  }

  @container (max-width: 480px) {
    .download-settings { width: 38px; }
    .download-settings > span:not(.anticon) { display: none; }
    .download-summary .task-summary { gap: 4px 10px; }
    .download-summary .task-summary > span:first-child { display: none; }
  }

  @container (max-width: 310px) {
    .download-table :deep(.ant-table-row) {
      grid-template-areas: 'file file' 'status status' 'time action';
    }
    .download-table :deep(.download-status-cell) { max-width: none; justify-self: stretch; }
    .download-table :deep(.download-status-cell > :first-child) { justify-content: start; }
    .download-details-label {
      display: none;
    }
  }

  :global(.download-config-modal .ant-modal) {
    max-width: calc(100vw - 24px);
  }

  :global(.download-config-modal .ant-modal-body) {
    overflow-wrap: anywhere;
  }

  @media (max-width: 640px) {
    :global(.download-config-modal .ant-modal) {
      top: 12px;
      margin: 0 auto;
      padding-bottom: 12px;
    }

    :global(.download-config-modal .ant-modal-body) {
      max-height: calc(100vh - 170px);
      overflow-y: auto;
    }
  }
</style>
