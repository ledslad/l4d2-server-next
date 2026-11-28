<script setup lang="ts">
  import { computed, onMounted, ref, watch } from 'vue';
  import { message } from 'ant-design-vue';
  import { api, type MapSyncCandidate, type MapSyncPolicy } from '../services/api';

  const saved = ref<MapSyncPolicy>();
  const candidates = ref<MapSyncCandidate[]>([]);
  const selected = ref(new Map<string, string>());
  const enabled = ref(false);
  const loading = ref(false);
  const saving = ref(false);
  const error = ref('');
  const search = ref('');
  const selectedOnly = ref(false);
  const page = ref(1);
  const pageSize = 15;

  const columns = [
    { title: '允许同步', key: 'selected', width: 88 },
    { title: '地图 / VPK', key: 'map' },
  ];

  const rows = computed(() => {
    const installed = new Set(candidates.value.map((row) => row.filename));
    const missing = [...selected.value.keys()].filter((name) => !installed.has(name))
      .map((filename) => ({ filename, title: filename, workshop_id: '', size_bytes: 0, entry_id: '' }));
    const query = search.value.trim().toLowerCase();
    return [...missing, ...candidates.value].filter((row) =>
      (!selectedOnly.value || selected.value.has(row.filename)) &&
      [row.filename, row.title, row.workshop_id].some((value) => value.toLowerCase().includes(query)));
  });
  const activeCount = computed(() => candidates.value.filter((row) => selected.value.get(row.filename) === row.entry_id).length);
  const dirty = computed(() => {
    const policy = saved.value;
    return policy && (policy.enabled !== enabled.value || Object.keys(policy.entries).length !== selected.value.size ||
      [...selected.value].some(([filename, entry]) => policy.entries[filename] !== entry));
  });

  watch([search, selectedOnly], () => { page.value = 1; });
  watch(() => rows.value.length, (count) => {
    page.value = Math.min(page.value, Math.max(1, Math.ceil(count / pageSize)));
  });

  function applyPolicy(policy: MapSyncPolicy) {
    saved.value = policy;
    selected.value = new Map(Object.entries(policy.entries));
    enabled.value = policy.enabled;
  }

  async function load() {
    loading.value = true;
    error.value = '';
    try {
      const data = await api.getMapSyncPolicy();
      candidates.value = data.candidates;
      applyPolicy(data.policy);
    } catch (cause) {
      error.value = (cause as Error).message;
    } finally {
      loading.value = false;
    }
  }

  async function save() {
    if (!saved.value || saving.value) return;
    saving.value = true;
    error.value = '';
    try {
      const policy = await api.setMapSyncPolicy({
        enabled: enabled.value,
        entries: Object.fromEntries(selected.value),
        revision: saved.value.revision,
      });
      applyPolicy(policy);
      message.success('同步白名单已保存');
    } catch (cause) {
      error.value = (cause as Error).message;
    } finally {
      saving.value = false;
    }
  }

  function selectEntry(filename: string, entry: string, checked: boolean) {
    if (checked) selected.value.set(filename, entry);
    else selected.value.delete(filename);
  }

  onMounted(load);
</script>

<template>
  <section class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <div class="flex items-center gap-3 font-medium">
          <a-switch v-model:checked="enabled" :disabled="!saved || loading || saving" aria-label="启用同步白名单" />
          <span>启用同步白名单</span>
          <a-tag v-if="saved" :color="saved.enabled ? 'success' : 'default'">
            {{ saved.enabled ? '已启用' : '未启用' }}
          </a-tag>
        </div>
        <p class="mb-0 mt-2 text-sm text-gray-500 dark:text-gray-400">
          启用后，支持白名单的 LytVPK 仅补齐勾选的 VPK，保留本机已有文件。旧版客户端需要更新。
        </p>
      </div>
      <div class="flex gap-2">
        <a-popconfirm v-if="dirty" title="放弃未保存的修改？" @confirm="load">
          <a-button :disabled="loading || saving">刷新</a-button>
        </a-popconfirm>
        <a-button v-else :disabled="loading || saving" @click="load">刷新</a-button>
        <a-button type="primary" :loading="saving" :disabled="!dirty || loading" @click="save">保存白名单</a-button>
      </div>
    </div>

    <a-alert v-if="error" :message="error" type="error" show-icon />
    <a-alert v-if="enabled && activeCount === 0" message="当前没有获准同步的 VPK，保存后客户端将不会补图。" type="info" show-icon />

    <div v-if="saved" class="flex flex-wrap items-center gap-x-4 gap-y-2">
      <a-input v-model:value="search" allow-clear class="!w-full sm:!w-80" placeholder="按地图名、VPK 文件名或工坊 ID 搜索" aria-label="搜索 VPK" />
      <a-checkbox v-model:checked="selectedOnly">仅看已勾选</a-checkbox>
      <span class="text-sm tabular-nums text-gray-500 dark:text-gray-400">
        已勾选 {{ selected.size }} 个
        <template v-if="activeCount < selected.size"> · {{ selected.size - activeCount }} 个待核对</template>
      </span>
    </div>

    <a-table
      v-if="saved || loading"
      size="small"
      table-layout="fixed"
      row-key="filename"
      :columns="columns"
      :data-source="rows"
      :loading="loading"
      :pagination="{ current: page, pageSize, showSizeChanger: false, onChange: (value: number) => page = value }"
      :locale="{ emptyText: '没有符合条件的 VPK' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'selected'">
          <a-checkbox
            :checked="selected.has(record.filename)"
            :disabled="loading || saving"
            :aria-label="'允许同步 ' + record.filename"
            @change="selectEntry(record.filename, record.entry_id, $event.target.checked)"
          />
        </template>
        <template v-else>
          <div class="wrap-anywhere font-medium">{{ record.title }}</div>
          <div class="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
            <span class="wrap-anywhere">{{ record.filename }}</span>
            <span v-if="record.size_bytes" class="tabular-nums">{{ (record.size_bytes / 1048576).toFixed(2) }} MB</span>
            <a
              v-if="record.workshop_id"
              :href="'https://steamcommunity.com/sharedfiles/filedetails/?id=' + encodeURIComponent(record.workshop_id)"
              target="_blank"
              rel="noopener noreferrer"
            >工坊 {{ record.workshop_id }}</a>
            <a-tag v-if="!record.entry_id" color="default" class="mr-0">文件已离开地图清单</a-tag>
            <a-button
              v-else-if="selected.has(record.filename) && selected.get(record.filename) !== record.entry_id"
              type="link"
              size="small"
              :disabled="saving || loading"
              @click="selectEntry(record.filename, record.entry_id, true)"
            >文件有变 · 允许当前版本</a-button>
          </div>
        </template>
      </template>
    </a-table>
  </section>
</template>
