<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { message } from 'ant-design-vue';
import { api, type MapCloudSyncConfig, type MapCloudSyncPreview } from '../services/api';
import { useMapCloudSyncStore } from '../stores/mapCloudSync';
import { formatBytes } from '../utils/format';

const props = defineProps<{ active: boolean }>();
const config = ref<MapCloudSyncConfig>({ enabled: false, url: '', path: '', username: '', password_set: false });
const password = ref('');
const cloudSync = useMapCloudSyncStore();
const status = computed(() => cloudSync.status);
const preview = ref<MapCloudSyncPreview>();
const loading = ref(false);
const busy = ref('');
const error = ref('');
const fileStates: Record<string, string> = {
  pending: '待同步或校验', verified: '已校验', done: '已完成', failed: '失败',
};
const fileActions: Record<string, string> = { verify: '校验', upload: '上传', delete: '清理云端' };
const rows = computed(() => {
  const files = new Map((status.value?.files ?? []).map(file => [file.name, file]));
  for (const task of status.value?.tasks ?? []) {
    const file = files.get(task.name);
    if (task.action === 'delete' && file) continue;
    if (task.action === 'upload' && task.status === 'done' && file?.status === 'pending' && !status.value?.running) continue;
    files.set(task.name, { ...task, size: task.size || file?.size });
  }
  return [...files.values()];
});

async function loadConfig() {
  loading.value = true;
  error.value = '';
  try {
    config.value = await api.getMapCloudSyncConfig();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '读取云同步配置失败';
  } finally {
    loading.value = false;
  }
}

async function save() {
  busy.value = 'save';
  error.value = '';
  try {
    config.value = await api.setMapCloudSyncConfig({ ...config.value, username: config.value.username || '', password: password.value || undefined });
    password.value = '';
    await cloudSync.refresh();
    message.success('云同步配置已保存');
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '保存云同步配置失败';
  } finally { busy.value = ''; }
}

async function checkConnection() {
  busy.value = 'test'; error.value = '';
  try { await api.testMapCloudSyncConnection(); message.success('WebDAV 连接正常'); }
  catch (reason) { error.value = reason instanceof Error ? reason.message : 'WebDAV 连接失败'; }
  finally { busy.value = ''; }
}

async function previewChanges() {
  busy.value = 'preview'; error.value = '';
  try { preview.value = await api.previewMapCloudSync(); }
  catch (reason) { error.value = reason instanceof Error ? reason.message : '获取同步差异失败'; }
  finally { busy.value = ''; }
}

async function runSync() {
  if (!preview.value) return;
  busy.value = 'run'; error.value = '';
  try {
    await api.runMapCloudSync(preview.value.config_key);
    message.success('同步任务已加入队列');
    preview.value = undefined;
    await cloudSync.refresh();
  } catch (reason) { error.value = reason instanceof Error ? reason.message : '启动同步失败'; }
  finally { busy.value = ''; }
}

watch(() => props.active, (active) => {
  if (active) {
    void loadConfig();
    void cloudSync.refresh();
  }
}, { immediate: true });
</script>

<template>
  <div class="space-y-4">
    <a-alert v-if="error || cloudSync.error" type="error" show-icon :message="error || cloudSync.error" />
    <a-card title="WebDAV 配置" :loading="loading">
      <a-form layout="vertical">
        <a-form-item label="启用云同步">
          <a-switch v-model:checked="config.enabled" />
        </a-form-item>
        <div class="grid gap-4 md:grid-cols-2">
          <a-form-item label="WebDAV 地址">
            <a-input v-model:value="config.url" placeholder="https://openlist.example/dav" />
          </a-form-item>
          <a-form-item label="远端目录">
            <a-input v-model:value="config.path" placeholder="l4d2/vpk" />
          </a-form-item>
          <a-form-item label="用户名">
            <a-input v-model:value="config.username" autocomplete="username" />
          </a-form-item>
          <a-form-item label="密码">
            <a-input-password v-model:value="password" autocomplete="new-password" :placeholder="config.password_set ? '已保存密码，留空则保持不变' : 'WebDAV 密码'" />
          </a-form-item>
        </div>
        <div class="flex flex-wrap gap-2">
          <a-button type="primary" :loading="busy === 'save'" @click="save">保存配置</a-button>
          <a-button :disabled="!config.enabled" :loading="busy === 'test'" @click="checkConnection">测试连接</a-button>
          <a-button :disabled="!config.enabled" :loading="busy === 'preview'" @click="previewChanges">预览差异</a-button>
        </div>
      </a-form>
    </a-card>

    <a-card title="同步状态">
      <div v-if="status" class="space-y-3">
        <a-alert v-if="status.initial_sync_pending" type="warning" show-icon message="首次同步或远端目录已变化，请先预览差异，确认后才会执行云端清理。" />
        <a-alert v-if="status.last_error" type="error" show-icon :message="status.last_error" />
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div class="rounded-md bg-gray-50 p-3 dark:bg-slate-800">状态：{{ status.running ? '同步中' : status.enabled ? '已启用' : '未启用' }}</div>
          <div class="rounded-md bg-gray-50 p-3 dark:bg-slate-800">本地 VPK：{{ status.local_files }}</div>
          <div class="rounded-md bg-gray-50 p-3 dark:bg-slate-800">云端 VPK：{{ status.remote_files }}</div>
          <div class="rounded-md bg-gray-50 p-3 dark:bg-slate-800">最近成功：{{ status.last_success_at ? new Date(status.last_success_at).toLocaleString() : '尚无' }}</div>
        </div>
        <a-button :disabled="!status.enabled || status.running" :loading="busy === 'preview' || busy === 'run'" @click="previewChanges">预览并立即同步</a-button>
        <a-table v-if="status.enabled" :data-source="rows" :pagination="{ pageSize: 10 }" :row-key="row => row.name" size="small">
          <a-table-column title="同步清单" data-index="name" />
          <a-table-column title="大小" data-index="size">
            <template #default="{ text }">{{ typeof text === 'number' ? formatBytes(text) : '—' }}</template>
          </a-table-column>
          <a-table-column title="操作" data-index="action">
            <template #default="{ text }">{{ fileActions[text] }}</template>
          </a-table-column>
          <a-table-column title="状态" data-index="status">
            <template #default="{ text }">{{ fileStates[text] }}</template>
          </a-table-column>
          <a-table-column v-if="rows.some(row => row.error)" title="错误" data-index="error" />
        </a-table>
      </div>
    </a-card>

    <a-modal :open="!!preview" title="确认云同步" ok-text="执行同步" cancel-text="取消" :confirm-loading="busy === 'run'" @ok="runSync" @cancel="preview = undefined">
      <template v-if="preview">
        <p>本地 {{ preview.local_files }} 个 VPK，云端 {{ preview.remote_files }} 个 VPK。</p>
        <p>待上传或更新 {{ preview.uploads.length }} 个，待清理 {{ preview.deletes.length }} 个。</p>
        <p v-if="preview.verify?.length">另有 {{ preview.verify.length }} 个同名同大小文件将在同步时校验，内容有差异时会更新。</p>
        <a-list v-if="preview.uploads.length" size="small" :data-source="preview.uploads">
          <template #renderItem="{ item }"><a-list-item>上传 {{ item.name }} · {{ formatBytes(item.size || 0) }}</a-list-item></template>
        </a-list>
        <a-alert v-if="preview.deletes.length" type="warning" show-icon message="确认后会删除下列云端文件。" />
        <a-list v-if="preview.deletes.length" size="small" :data-source="preview.deletes">
          <template #renderItem="{ item }"><a-list-item>{{ item.name }} · {{ formatBytes(item.size || 0) }}</a-list-item></template>
        </a-list>
      </template>
    </a-modal>
  </div>
</template>
