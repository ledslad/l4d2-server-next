<script setup lang="ts">
  import { computed, onBeforeUnmount, ref } from 'vue';
  import { message } from 'ant-design-vue';
  import {
    CloseCircleOutlined,
    ExclamationCircleOutlined,
    CloudUploadOutlined,
    FileZipOutlined,
    LoadingOutlined,
    PlayCircleOutlined,
  } from '@ant-design/icons-vue';
  import {
    api,
    DiskLimitError,
    MapImportRejectedError,
    type MapImportViolation,
    type DiskLimitInfo,
    type MapUploadProgressEvent,
  } from '../services/api';
  import MapImportRejectionDetails from './MapImportRejectionDetails.vue';
  import { formatBytes, formatPercent } from '../utils/format';
  import './mapTaskPanels.css';

  type MapUploadPhase = 'initializing' | 'uploading' | 'processing';

  interface MapUploadFailure {
    stage: MapUploadPhase;
    message: string;
    violations?: MapImportViolation[];
  }

  const emit = defineEmits<{
    uploaded: [filename: string];
  }>();

  const fileList = ref<any[]>([]);
  const uploadSpeeds = ref<Record<string, string>>({});
  const uploadStates = ref<Record<string, { uploadId: string }>>({});
  const uploadControllers = ref<Record<string, AbortController>>({});
  const uploadPercents = ref<Record<string, number>>({});
  const uploadPhases = ref<Record<string, MapUploadPhase>>({});
  const uploadFailures = ref<Record<string, MapUploadFailure>>({});
  const uploadCounts = computed(() => ({
    active: fileList.value.filter((file) => file.status === 'uploading').length,
    done: fileList.value.filter((file) => file.status === 'done').length,
    errors: fileList.value.filter((file) => file.status === 'error').length,
  }));

  // 磁盘使用率超过限制时的二次确认状态。只有管理员会走到这里：
  // 后端在 507 响应里用 can_force 标明当前角色能否确认。
  const diskConfirmOpen = ref(false);
  const diskConfirmFileName = ref('');
  const diskConfirmFileSize = ref(0);
  const diskConfirmInfo = ref<DiskLimitInfo | null>(null);
  let resolveDiskConfirm: ((confirmed: boolean) => void) | null = null;

  const askDiskConfirm = (fileName: string, fileSize: number, info: DiskLimitInfo) => {
    // 同一时刻只处理一个超限确认，避免多个弹窗互相覆盖待决状态
    if (resolveDiskConfirm) return Promise.resolve(false);

    return new Promise<boolean>((resolve) => {
      diskConfirmFileName.value = fileName;
      diskConfirmFileSize.value = fileSize;
      diskConfirmInfo.value = info;
      resolveDiskConfirm = resolve;
      diskConfirmOpen.value = true;
    });
  };

  const settleDiskConfirm = (confirmed: boolean) => {
    diskConfirmOpen.value = false;
    const resolve = resolveDiskConfirm;
    resolveDiskConfirm = null;
    resolve?.(confirmed);
  };

  // 组件卸载时结束待决确认，避免上传流程挂起
  onBeforeUnmount(() => settleDiskConfirm(false));

  const normalizeUploadErrorMessage = (error: unknown, fallback: string) => {
    const messageText =
      error instanceof Error ? error.message : typeof error === 'string' ? error : '';
    return (messageText || fallback).replace(/\s+/g, ' ').trim() || fallback;
  };

  const getUploadFailureTitle = (stage: MapUploadPhase) => {
    if (stage === 'processing') return '处理失败';
    if (stage === 'uploading') return '上传中断';
    return '上传失败';
  };

  const getUploadErrorSummary = (messageText: string) => {
    const characters = Array.from(messageText);
    return characters.length > 80 ? `${characters.slice(0, 80).join('')}…` : messageText;
  };

  const getUploadFailureLabel = (failure?: MapUploadFailure) =>
    failure
      ? `${getUploadFailureTitle(failure.stage)}：${getUploadErrorSummary(failure.message)}`
      : '上传失败';

  const getUploadFailureTooltip = (failure?: MapUploadFailure) =>
    failure ? `${getUploadFailureTitle(failure.stage)}：${failure.message}` : '上传失败';

  const getTrackedUploadPhase = (fileName: string, fallback: MapUploadPhase): MapUploadPhase =>
    uploadPhases.value[fileName] || fallback;

  const customRequest = async (options: any) => {
    const { file, onSuccess, onError, onProgress } = options;
    const fileName = file.name;
    const previousState = uploadStates.value[fileName];

    if (uploadPhases.value[fileName] === 'processing') {
      const error = new Error('同名文件正在服务端处理中，请等待完成后再上传');
      message.warning(`${fileName} 上传失败：${error.message}`);
      onError(error);
      if (file.uid !== undefined) {
        fileList.value = fileList.value.filter((item: any) => item.uid !== file.uid);
      }
      return;
    }

    const existingController = uploadControllers.value[fileName];
    if (existingController) {
      existingController.abort();
      if (uploadControllers.value[fileName] === existingController) {
        delete uploadControllers.value[fileName];
      }
    }
    if (previousState) {
      delete uploadStates.value[fileName];
      try {
        await api.cancelUpload(previousState.uploadId);
      } catch (e: any) {
        message.warning(`清理 ${fileName} 的上一次上传失败，将由服务器定时清理: ${e.message}`);
      }
    }

    if (file.uid !== undefined) {
      fileList.value = fileList.value.filter(
        (item: any) => item.uid === file.uid || item.name !== fileName
      );
    }

    const controller = new AbortController();
    uploadControllers.value[fileName] = controller;
    let currentUploadId = '';
    let currentStage: MapUploadPhase = 'initializing';
    const isCurrentUpload = () => uploadControllers.value[fileName] === controller;

    uploadPhases.value[fileName] = currentStage;
    delete uploadFailures.value[fileName];
    delete uploadSpeeds.value[fileName];
    delete uploadPercents.value[fileName];

    try {
      let force = false;
      for (;;) {
        try {
          const result = await api.uploadMap(
            file,
            (event: MapUploadProgressEvent) => {
              if (!isCurrentUpload()) return;
              currentStage = event.phase;
              uploadPhases.value[fileName] = event.phase;
              uploadPercents.value[fileName] = event.percent;
              if (event.phase === 'uploading') {
                uploadSpeeds.value[fileName] = event.speed;
              } else {
                delete uploadSpeeds.value[fileName];
              }
              onProgress({ percent: event.percent });
            },
            controller.signal,
            (uploadId: string) => {
              if (!isCurrentUpload()) return;
              currentUploadId = uploadId;
              currentStage = 'uploading';
              uploadPhases.value[fileName] = currentStage;
              uploadStates.value[fileName] = { uploadId };
            },
            { force }
          );

          if (!isCurrentUpload()) {
            onError(new Error('上传任务已被新的同名上传替换'));
            return;
          }

          delete uploadSpeeds.value[fileName];
          delete uploadControllers.value[fileName];
          if (result.success) {
            if (uploadStates.value[fileName]?.uploadId === currentUploadId) {
              delete uploadStates.value[fileName];
            }
            delete uploadPhases.value[fileName];
            delete uploadFailures.value[fileName];
            delete uploadPercents.value[fileName];
            message.success(`${fileName} 上传成功`);
            onSuccess('Ok');
            emit('uploaded', fileName);
          } else {
            const errorMessage = normalizeUploadErrorMessage(result.error, '分片上传失败');
            uploadStates.value[fileName] = { uploadId: result.uploadId };
            uploadPhases.value[fileName] = 'uploading';
            uploadFailures.value[fileName] = { stage: 'uploading', message: errorMessage };
            const currentPercent = uploadPercents.value[fileName] || file.percent || 0;
            message.warning(`${fileName} 上传中断：${errorMessage}；可点击继续上传恢复`);
            onProgress({ percent: currentPercent });
            onError(new Error(errorMessage));
          }
          return;
        } catch (uploadFailure: unknown) {
          const uploadError =
            uploadFailure instanceof Error
              ? uploadFailure
              : new Error(normalizeUploadErrorMessage(uploadFailure, '上传失败'));

          // 使用率超过限制且后端允许确认（仅管理员）：确认后带上 force 重试一次。
          // 预判空间不足（disk_space_insufficient）永远不会进入这里。
          if (
            !force &&
            uploadError instanceof DiskLimitError &&
            uploadError.info.code === 'disk_usage_exceeded' &&
            uploadError.info.can_force &&
            isCurrentUpload()
          ) {
            const confirmed = await askDiskConfirm(fileName, file.size, uploadError.info);
            if (confirmed && isCurrentUpload() && !controller.signal.aborted) {
              force = true;
              currentStage = 'initializing';
              uploadPhases.value[fileName] = currentStage;
              continue;
            }
          }

          throw uploadError;
        }
      }
    } catch (error: unknown) {
      const uploadError =
        error instanceof Error
          ? error
          : new Error(normalizeUploadErrorMessage(error, '上传失败'));
      if (!isCurrentUpload()) {
        onError(uploadError);
        return;
      }

      delete uploadSpeeds.value[fileName];
      delete uploadControllers.value[fileName];
      const currentPercent = uploadPercents.value[fileName] || file.percent || 0;
      const errorMessage = normalizeUploadErrorMessage(uploadError, '上传失败');
      if (controller.signal.aborted || errorMessage === '上传已取消') {
        if (uploadStates.value[fileName]?.uploadId === currentUploadId) {
          delete uploadStates.value[fileName];
        }
        delete uploadPhases.value[fileName];
        delete uploadFailures.value[fileName];
        delete uploadPercents.value[fileName];
        onProgress({ percent: currentPercent });
        onError(uploadError);
        return;
      }
      if (uploadStates.value[fileName]?.uploadId === currentUploadId) {
        delete uploadStates.value[fileName];
      }
      uploadPhases.value[fileName] = currentStage;
      uploadFailures.value[fileName] = {
        stage: currentStage,
        message: errorMessage,
        violations: uploadError instanceof MapImportRejectedError ? uploadError.violations : undefined,
      };
      message.error(`${fileName} ${getUploadFailureTitle(currentStage)}：${errorMessage}`);
      onProgress({ percent: currentPercent });
      onError(uploadError);
    }
  };

  const resumeUpload = async (fileItem: any) => {
    const fileName = fileItem.name;
    const state = uploadStates.value[fileName];
    if (!state) return;

    const targetFile = fileList.value.find((file: any) => file.uid === fileItem.uid);
    const currentPercent = targetFile?.percent || 0;
    if (targetFile) {
      targetFile.status = 'uploading';
    }

    const controller = new AbortController();
    uploadControllers.value[fileName] = controller;
    let currentStage: MapUploadPhase = 'uploading';
    const isCurrentUpload = () => uploadControllers.value[fileName] === controller;

    uploadPhases.value[fileName] = currentStage;
    delete uploadFailures.value[fileName];
    delete uploadSpeeds.value[fileName];

    try {
      const fileObject = fileItem.originFileObj || fileItem;
      await api.resumeUpload(
        state.uploadId,
        fileObject,
        (event: MapUploadProgressEvent) => {
          if (!isCurrentUpload()) return;
          currentStage = event.phase;
          uploadPhases.value[fileName] = event.phase;
          uploadPercents.value[fileName] = event.percent;
          if (event.phase === 'uploading') {
            uploadSpeeds.value[fileName] = event.speed;
          } else {
            delete uploadSpeeds.value[fileName];
          }
          if (targetFile) {
            targetFile.percent = event.percent;
          }
        },
        controller.signal
      );

      if (!isCurrentUpload()) {
        if (targetFile) targetFile.status = 'error';
        return;
      }

      delete uploadSpeeds.value[fileName];
      delete uploadStates.value[fileName];
      delete uploadControllers.value[fileName];
      delete uploadPercents.value[fileName];
      delete uploadPhases.value[fileName];
      delete uploadFailures.value[fileName];
      message.success(`${fileName} 上传成功`);
      if (targetFile) {
        targetFile.status = 'done';
        targetFile.percent = 100;
      }
      emit('uploaded', fileName);
    } catch (error: unknown) {
      if (!isCurrentUpload()) {
        if (targetFile) targetFile.status = 'error';
        return;
      }

      delete uploadSpeeds.value[fileName];
      delete uploadControllers.value[fileName];
      const failedPercent = uploadPercents.value[fileName] || currentPercent;
      const errorMessage = normalizeUploadErrorMessage(error, '续传失败');
      if (controller.signal.aborted || errorMessage === '上传已取消') {
        if (targetFile) {
          targetFile.status = 'error';
          targetFile.percent = failedPercent;
        }
        return;
      }
      const failureStage = getTrackedUploadPhase(fileName, currentStage);
      if (failureStage === 'processing' && uploadStates.value[fileName]?.uploadId === state.uploadId) {
        delete uploadStates.value[fileName];
      }
      uploadPhases.value[fileName] = failureStage;
      uploadFailures.value[fileName] = {
        stage: failureStage,
        message: errorMessage,
        violations: error instanceof MapImportRejectedError ? error.violations : undefined,
      };
      message.error(`${fileName} ${getUploadFailureTitle(failureStage)}：${errorMessage}`);
      if (targetFile) {
        targetFile.status = 'error';
        targetFile.percent = failedPercent;
      }
    }
  };

  const removeUploadFile = async (uid: string) => {
    const file = fileList.value.find((item: any) => item.uid === uid);
    if (!file) return;
    const state = uploadStates.value[file.name];

    if (file.status === 'uploading' && uploadPhases.value[file.name] === 'processing') {
      message.info('服务端正在处理该文件，暂时无法取消');
      return;
    }

    const controller = uploadControllers.value[file.name];
    if (controller) {
      controller.abort();
      if (uploadControllers.value[file.name] === controller) {
        delete uploadControllers.value[file.name];
      }
    }

    delete uploadStates.value[file.name];
    delete uploadSpeeds.value[file.name];
    delete uploadPercents.value[file.name];
    delete uploadPhases.value[file.name];
    delete uploadFailures.value[file.name];

    fileList.value = fileList.value.filter((item: any) => item.uid !== uid);

    if (state) {
      try {
        await api.cancelUpload(state.uploadId);
      } catch (e: any) {
        message.warning(`清理 ${file.name} 的上传临时文件失败，将由服务器定时清理: ${e.message}`);
      }
    }
  };
</script>

<template>
  <div class="map-task-panel upload-panel">
    <a-upload-dragger
      v-model:fileList="fileList"
      name="file"
      :multiple="true"
      :customRequest="customRequest"
      :showUploadList="false"
    >
      <div class="upload-prompt">
        <CloudUploadOutlined class="upload-icon" />
        <div class="text-base font-semibold"><span>选择文件</span> 或拖拽地图到这里</div>
        <div class="upload-hint">支持多选 · VPK、ZIP、RAR、7z</div>
        <div class="upload-hint">VPK 文件缺少扩展名时会自动补齐。</div>
      </div>
    </a-upload-dragger>

    <div v-if="fileList.length" class="task-summary mt-5 mb-3" aria-live="polite">
      <span><FileZipOutlined /> 上传队列 <b>{{ fileList.length }}</b></span>
      <span v-if="uploadCounts.active">进行中 <b>{{ uploadCounts.active }}</b></span>
      <span>已完成 <b>{{ uploadCounts.done }}</b></span>
      <span v-if="uploadCounts.errors">异常 <b>{{ uploadCounts.errors }}</b></span>
    </div>
    <ul v-if="fileList.length" class="task-list">
      <li v-for="file in fileList" :key="file.uid" class="task-row">
        <div class="upload-row" :class="{ resumable: file.status === 'error' && uploadStates[file.name] }">
          <div class="min-w-0">
            <div class="font-semibold" :title="file.name">{{ file.name }}</div>
            <div class="task-meta">
              <span v-if="file.status === 'done'" class="upload-done">上传成功</span>
              <span v-else-if="file.status === 'uploading'" class="task-label">
                <template v-if="uploadPhases[file.name] === 'processing'"><LoadingOutlined spin /> 服务端处理中</template>
                <template v-else>{{ uploadPhases[file.name] === 'initializing' ? '初始化中' : '上传中' }}</template>
              </span>
              <span v-if="file.size != null">{{ formatBytes(file.size) }}</span>
              <span v-if="file.status === 'uploading' && uploadSpeeds[file.name]">{{ uploadSpeeds[file.name] }}</span>
              <span v-if="file.status === 'uploading' || file.status === 'error'">
                {{ formatPercent(uploadPercents[file.name] || file.percent || 0) }}
              </span>
            </div>
            <a-tooltip
              v-if="file.status === 'error' && uploadFailures[file.name]"
              :title="getUploadFailureTooltip(uploadFailures[file.name])"
            >
              <span class="upload-error">
                {{ getUploadFailureLabel(uploadFailures[file.name]) }}
              </span>
            </a-tooltip>
            <span v-else-if="file.status === 'error'" class="upload-error">
              上传失败
            </span>
          </div>
          <div class="upload-actions">
            <a-button
              v-if="file.status === 'error' && uploadStates[file.name]"
              type="link"
              size="small"
              class="!flex !items-center"
              @click="resumeUpload(file)"
            >
              <template #icon><PlayCircleOutlined /></template>
              继续上传
            </a-button>
            <a-button
              v-if="file.status === 'uploading' && uploadPhases[file.name] !== 'processing'"
              type="text"
              size="small"
              danger
              @click="removeUploadFile(file.uid)"
            >
              取消
            </a-button>
            <a-button
              v-else-if="file.status !== 'uploading'"
              type="text"
              size="small"
              danger
              :aria-label="'移除 ' + file.name"
              title="移除记录"
              @click="removeUploadFile(file.uid)"
            >
              <template #icon><CloseCircleOutlined /></template>
            </a-button>
          </div>
        </div>
        <MapImportRejectionDetails
          v-if="file.status === 'error' && uploadFailures[file.name]?.violations?.length"
          :violations="uploadFailures[file.name]?.violations || []"
        />
        <a-progress
          v-if="file.status === 'uploading' || file.status === 'done' || file.status === 'error'"
          :aria-label="file.name + ' 上传进度 ' + formatPercent(uploadPercents[file.name] || file.percent || 0)"
          :percent="Number((uploadPercents[file.name] || file.percent || 0).toFixed(1))"
          size="small"
          :show-info="false"
          :status="
            file.status === 'error'
              ? 'exception'
              : file.status === 'done'
                ? 'success'
                : 'active'
          "
        />
      </li>
    </ul>

    <a-modal
      v-model:open="diskConfirmOpen"
      title="磁盘使用率超过限制"
      ok-text="仍然上传"
      ok-type="danger"
      cancel-text="取消"
      centered
      width="min(520px, 95vw)"
      @ok="settleDiskConfirm(true)"
      @cancel="settleDiskConfirm(false)"
    >
      <div v-if="diskConfirmInfo" class="space-y-3">
        <div class="flex items-start gap-2 text-sm text-gray-600 dark:text-gray-400">
          <ExclamationCircleOutlined class="mt-0.5 shrink-0 text-amber-500" />
          <span>
            服务器地图目录所在分区空间紧张，继续上传可能留下无法自动清理的临时文件。
          </span>
        </div>

        <div class="space-y-2 rounded-lg border border-gray-200 bg-gray-50/80 p-3 dark:border-slate-700 dark:bg-slate-950/40">
          <div class="flex items-center justify-between gap-3 text-sm">
            <span class="text-gray-500 dark:text-gray-400">当前使用率</span>
            <span class="font-medium text-gray-800 dark:text-gray-100">
              {{ formatPercent(diskConfirmInfo.used_percent) }}
            </span>
          </div>
          <div class="flex items-center justify-between gap-3 text-sm">
            <span class="text-gray-500 dark:text-gray-400">使用率上限</span>
            <span class="font-medium text-gray-800 dark:text-gray-100">
              {{ diskConfirmInfo.limit_percent }}%
            </span>
          </div>
          <div class="flex items-center justify-between gap-3 text-sm">
            <span class="text-gray-500 dark:text-gray-400">剩余可用空间</span>
            <span class="font-medium text-gray-800 dark:text-gray-100">
              {{ formatBytes(diskConfirmInfo.free_bytes) }}
            </span>
          </div>
          <div class="flex items-center justify-between gap-3 text-sm">
            <span class="shrink-0 text-gray-500 dark:text-gray-400">本次文件</span>
            <span class="min-w-0 truncate font-medium text-gray-800 dark:text-gray-100" :title="diskConfirmFileName">
              {{ diskConfirmFileName }}（{{ formatBytes(diskConfirmFileSize) }}）
            </span>
          </div>
        </div>

        <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-5 text-amber-700 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-400">
          <div>上传会先保存分片再合并或解压，峰值占用可能达到文件大小的 2 倍。</div>
          <div>空间不足时上传会中途失败并留下临时文件，由服务器定时清理。</div>
          <div>本次确认会记入操作审计日志。</div>
        </div>
      </div>
    </a-modal>
  </div>
</template>

<style scoped>
  .upload-panel :deep(.ant-upload.ant-upload-drag) {
    height: auto;
    border-color: color-mix(in srgb, var(--task-accent) 35%, var(--task-line));
    border-radius: 8px;
    background: var(--task-soft);
  }

  .upload-panel :deep(.ant-upload.ant-upload-drag:is(:hover, :focus-within, .ant-upload-drag-hover)) {
    background: var(--task-tint);
    border-color: var(--task-accent);
  }

  .upload-prompt {
    padding: 14px;
  }

  .upload-icon {
    margin-bottom: 8px;
    color: var(--task-accent);
    font-size: 36px;
  }

  .upload-prompt div > span { color: var(--task-accent); }
  .upload-hint { margin-top: 4px; color: var(--task-muted); font-size: 13px; }
  .upload-done { color: var(--task-success); }
  .upload-error { color: var(--task-error); font-size: 13px; }

  .upload-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 10px;
  }

  .upload-actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 6px;
  }

  .upload-actions .ant-btn { min-width: 32px; height: 32px; }
  .upload-panel .task-row > .ant-progress { display: block; margin: 4px 0 0; line-height: 1; }

  @container (max-width: 480px) {
    .upload-prompt { padding: 6px; }
    .upload-row.resumable { grid-template-columns: minmax(0, 1fr); gap: 4px; }
  }
</style>
