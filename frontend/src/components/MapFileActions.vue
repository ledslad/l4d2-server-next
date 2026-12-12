<script setup lang="ts">
  import { Dropdown, message } from 'ant-design-vue';
  import {
    CompressOutlined, CopyOutlined, DeleteOutlined, EditOutlined, EllipsisOutlined,
    FileTextOutlined, LinkOutlined, LockOutlined, RightOutlined, UnlockOutlined,
  } from '@ant-design/icons-vue';
  import type { MapLifecycleItem } from '../services/api';
  import { copyToClipboard } from '../utils/clipboard';

  const props = defineProps<{
    file: MapLifecycleItem;
    single: boolean;
    admin: boolean;
    available: boolean;
    steamURL: string;
    removing: boolean;
    locking: boolean;
    trimming: boolean;
    loadError: boolean;
  }>();
  const emit = defineEmits<{
    details: []; lock: []; rename: []; trim: []; remove: [];
  }>();
  const getBody = () => document.body;
  const copyName = async () => {
    if (await copyToClipboard(props.file.name)) message.success('文件名已复制');
    else message.error('复制失败：' + props.file.name);
  };
</script>

<template>
  <div class="file-actions" :class="{ single }">
    <button type="button" class="details" :disabled="!available" @click="emit('details')"
      :title="available ? '查看详情' : '暂无工坊或章节信息'" :aria-label="'查看 ' + file.name + ' 详情'">
      <template v-if="single">查看详情 <RightOutlined /></template>
      <FileTextOutlined v-else />
    </button>
    <a-button v-if="admin" type="text" size="small" class="lock" :class="{ locked: file.locked }"
      :loading="locking" :disabled="removing || locking || file.missing || loadError"
      :title="file.locked ? '解锁地图' : '锁定地图，删除和自动清理时保留'"
      :aria-label="(file.locked ? '解锁 ' : '锁定 ') + file.name" @click="emit('lock')">
      <template #icon><LockOutlined v-if="file.locked" /><UnlockOutlined v-else /></template>
    </a-button>
    <Dropdown :trigger="['click']" placement="bottomRight" :get-popup-container="getBody">
      <button type="button" title="更多文件操作" :aria-label="file.name + ' 更多操作'"><EllipsisOutlined /></button>
      <template #overlay>
        <a-menu>
          <a-menu-item key="copy" @click="copyName"><CopyOutlined /> 复制文件名</a-menu-item>
          <a-menu-item v-if="steamURL" key="steam">
            <a :href="steamURL" target="_blank" rel="noopener noreferrer"><LinkOutlined /> Steam 创意工坊</a>
          </a-menu-item>
          <template v-if="!file.missing && file.size_label !== 'unknown'">
            <a-menu-item key="rename" :disabled="removing" @click="emit('rename')"><EditOutlined /> 重命名</a-menu-item>
            <a-menu-item key="trim" :disabled="trimming || removing" @click="emit('trim')">
              <CompressOutlined /> {{ trimming ? '精简中…' : '精简' }}
            </a-menu-item>
          </template>
          <a-menu-divider />
          <a-menu-item key="remove" danger :disabled="file.locked || removing || locking || loadError"
            :title="file.locked ? '地图已锁定，请先解锁' : '删除'" @click="emit('remove')">
            <DeleteOutlined /> {{ file.locked ? '已锁定，请先解锁' : '删除' }}
          </a-menu-item>
        </a-menu>
      </template>
    </Dropdown>
  </div>
</template>

<style scoped>
  .file-actions { display: flex; align-items: center; justify-content: end; gap: 2px; }
  .file-actions button {
    display: inline-flex; align-items: center; justify-content: center; gap: 3px;
    border-radius: 5px; width: 32px; height: 32px; padding: 0; font-size: 15px;
    color: var(--map-muted); cursor: pointer;
  }
  .file-actions .locked { color: var(--map-amber); }
  .file-actions button:disabled { opacity: .5; cursor: not-allowed; }
  .file-actions button:hover:not(:disabled) { background: var(--map-pale); color: var(--map-blue); }
  .single .lock { order: -1; }
  .single .details { color: var(--map-blue); width: auto; white-space: nowrap; font-size: 13px; }
  .single .details :deep(svg) { width: 11px; }
  @media (pointer: coarse) { .file-actions button { height: 42px; } }
</style>
