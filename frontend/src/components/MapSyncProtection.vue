<script setup lang="ts">
  import { computed, onMounted, ref, watch } from 'vue';
  import { message } from 'ant-design-vue';
  import { PlusOutlined, ReloadOutlined, SafetyOutlined, SearchOutlined } from '@ant-design/icons-vue';
  import { api, type MapSyncProtection, type MapSyncProtectionCandidate, type MapSyncProtectionDetails } from '../services/api';
  import MapSyncAllowlist from './MapSyncAllowlist.vue';
  import './mapTaskPanels.css';

  const settings = ref<MapSyncProtection>();
  const showApproval = ref(false);
  const loading = ref(false);
  const saving = ref(false);
  const searching = ref(false);
  const error = ref('');
  const previewError = ref('');
  const search = ref('');
  const input = ref('');
  const candidates = ref<MapSyncProtectionCandidate[]>([]);
  const page = ref(1);
  const pageSize = 15;
  let previewRequest = 0;

  const rules = computed(() => settings.value?.rules ?? []);
  const filtered = computed(() => {
    const query = search.value.trim().toLowerCase();
    return rules.value.filter((rule) => {
      const detail = settings.value?.details?.[rule];
      return [rule, detail?.title, detail?.filename].some((value) => value?.toLowerCase().includes(query));
    });
  });
  const pageRows = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize));

  watch(search, () => { page.value = 1; });
  watch(() => filtered.value.length, (count) => {
    page.value = Math.min(page.value, Math.max(1, Math.ceil(count / pageSize)));
  });
  watch(input, () => {
    previewRequest++;
    candidates.value = [];
    previewError.value = '';
    searching.value = false;
  }, { flush: 'sync' });

  function ruleLabel(rule: string) {
    return /^\d+$/.test(rule) ? '按工坊 ID' : '按文件名';
  }

  function exists(rule: string) {
    return rules.value.some((item) => item.toLowerCase() === rule.toLowerCase());
  }

  function candidateDetails(candidate: MapSyncProtectionCandidate): MapSyncProtectionDetails | undefined {
    const local = candidate.matches[0];
    return candidate.details ?? (local ? { title: local.title, filename: local.filename } : undefined);
  }

  async function load() {
    loading.value = true;
    error.value = '';
    try {
      const { protection, approval } = await api.getMapSyncProtection();
      settings.value = protection;
      showApproval.value = approval.enabled || Object.keys(approval.entries).length > 0;
    } catch (cause) {
      error.value = (cause as Error).message;
    } finally {
      loading.value = false;
    }
  }

  async function preview() {
    const query = input.value.trim();
    if (!query || searching.value || saving.value || loading.value) return;
    const request = ++previewRequest;
    searching.value = true;
    previewError.value = '';
    try {
      const matches = await api.previewMapSyncProtection(query);
      if (request !== previewRequest) return;
      const [candidate] = matches;
      if (matches.length === 1 && candidate && ruleLabel(candidate.value) === '按文件名') {
        await addRule(candidate);
      } else {
        candidates.value = matches;
      }
    } catch (cause) {
      if (request === previewRequest) previewError.value = (cause as Error).message;
    } finally {
      if (request === previewRequest) searching.value = false;
    }
  }

  async function addRule(candidate: MapSyncProtectionCandidate) {
    if (exists(candidate.value)) {
      previewError.value = '这条规则已在保护名单中';
      return;
    }
    await save([...rules.value, candidate.value], candidate.value, candidateDetails(candidate));
  }

  async function save(next: string[], added?: string, detail?: MapSyncProtectionDetails) {
    if (!settings.value || saving.value || loading.value) return;
    saving.value = true;
    error.value = '';
    try {
      const details = added && detail ? { [added]: detail } : undefined;
      settings.value = await api.setMapSyncProtection({ rules: next, revision: settings.value.revision, details });
      if (added) {
        if (search.value) {
          search.value = '';
          await Promise.resolve();
        }
        page.value = Math.floor(settings.value.rules.indexOf(added) / pageSize) + 1;
        input.value = '';
      }
      message.success(added ? '已加入同步保护' : '已移除同步保护');
    } catch (cause) {
      error.value = (cause as Error).message;
    } finally {
      saving.value = false;
    }
  }

  onMounted(load);
</script>

<template>
  <section class="map-task-panel protection-panel space-y-4">
    <div class="task-toolbar sync-intro">
      <p class="m-0 min-w-0 flex-1">
        与当前服务器同步时，LytVPK 会保留名单中的文件，跳过下载、替换和旧图清理。
      </p>
      <a-button :loading="loading" :disabled="saving || searching" @click="load">
        <template #icon><ReloadOutlined /></template>
        刷新
      </a-button>
    </div>

    <a-alert v-if="error" :message="error" type="error" show-icon class="wrap-anywhere" />
    <template v-if="settings">
      <form
        id="map-sync-protection-form"
        class="sync-form space-y-3"
        @submit.prevent="preview"
      >
        <div class="task-toolbar sync-add">
          <a-input
            id="map-sync-protection-input"
            v-model:value="input"
            aria-label="工坊 ID 或 VPK 文件名"
            placeholder="输入工坊 ID 或 VPK 文件名"
            :disabled="saving || loading"
          />
          <a-button type="primary" html-type="submit" :loading="searching" :disabled="!input.trim() || saving || loading">
            <template #icon><PlusOutlined /></template>
            添加保护
          </a-button>
        </div>
        <a-alert v-if="previewError" :message="previewError" type="warning" class="wrap-anywhere" />
        <ul v-if="candidates.length" class="task-list sync-candidates bg-white dark:bg-gray-900" aria-live="polite">
          <li v-for="candidate in candidates" :key="candidate.value" class="task-row sync-row">
            <div class="min-w-0 wrap-anywhere">
              <div class="font-medium">{{ candidateDetails(candidate)?.title || candidateDetails(candidate)?.filename || candidate.value }}</div>
              <div class="task-meta">
                <span class="task-label">{{ ruleLabel(candidate.value) }}</span>
                <span>{{ candidate.value }}</span>
                <span v-if="candidateDetails(candidate)?.filename && candidateDetails(candidate)?.filename !== candidate.value">{{ candidateDetails(candidate)?.filename }}</span>
              </div>
              <div v-if="candidate.workshop_miss" class="mt-1 text-xs text-amber-700 dark:text-amber-300">工坊项目查不到，可能已下架。仍要按此 ID 保存？</div>
            </div>
            <a-button
              :type="candidate.workshop_miss ? 'default' : 'primary'"
              :disabled="saving || loading || searching || exists(candidate.value)"
              @click="addRule(candidate)"
            >{{ exists(candidate.value) ? '已保护' : candidate.workshop_miss ? '仍然保存' : candidates.length > 1 ? ruleLabel(candidate.value) + '保存' : '确认保存' }}</a-button>
          </li>
        </ul>
        <a-button v-if="candidates.length" size="small" type="text" :disabled="saving || searching" @click="candidates = []">取消</a-button>
      </form>

      <div>
        <div class="task-toolbar sync-search mb-3 justify-between">
          <div class="task-summary">
            <span><SafetyOutlined /> 已保护 <b>{{ rules.length }}</b></span>
            <span v-if="search.trim()">匹配 <b>{{ filtered.length }}</b></span>
          </div>
          <a-input v-if="rules.length" v-model:value="search" allow-clear placeholder="搜索已保护条目" aria-label="搜索保护名单">
            <template #prefix><SearchOutlined /></template>
          </a-input>
        </div>
        <ul v-if="pageRows.length" class="task-list">
          <li v-for="rule in pageRows" :key="rule" class="task-row sync-row">
            <div class="min-w-0 wrap-anywhere">
              <div class="font-semibold">{{ settings.details?.[rule]?.title || settings.details?.[rule]?.filename || rule }}</div>
              <div class="task-meta">
                <span class="task-label" :class="{ 'filename-label': ruleLabel(rule) === '按文件名' }">{{ ruleLabel(rule) }}</span>
                <span v-if="settings.details?.[rule]?.title || settings.details?.[rule]?.filename">{{ rule }}</span>
                <span v-if="settings.details?.[rule]?.title && settings.details[rule]?.filename && settings.details[rule]?.filename !== rule">{{ settings.details[rule]?.filename }}</span>
              </div>
            </div>
            <a-button size="small" type="text" danger :disabled="saving || loading || searching" :aria-label="'取消保护 ' + rule" @click="save(rules.filter((item) => item !== rule))">取消保护</a-button>
          </li>
        </ul>
        <div v-else class="task-list task-empty">
          <SearchOutlined v-if="search.trim()" />
          <SafetyOutlined v-else />
          {{ search.trim() ? '没有符合搜索条件的条目' : '暂未添加保护规则' }}
        </div>
        <div v-if="filtered.length > pageSize" class="mt-3 flex justify-end">
          <a-pagination v-model:current="page" size="small" :total="filtered.length" :page-size="pageSize" :show-size-changer="false" />
        </div>
      </div>

      <a-collapse v-if="showApproval" ghost>
        <a-collapse-panel key="approval" header="已有的下载许可设置">
          <MapSyncAllowlist />
        </a-collapse-panel>
      </a-collapse>
    </template>
  </section>
</template>

<style scoped>
  .sync-intro,
  .sync-search .anticon { color: var(--task-muted); }

  .sync-form {
    padding: 16px;
    border: 1px solid var(--task-line);
    border-radius: 8px;
    background: var(--task-soft);
  }

  .sync-add > .ant-input { flex: 1 1 200px; min-width: 0; }
  .sync-search > .ant-input-affix-wrapper { width: min(100%, 292px); }

  .sync-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 10px;
    align-items: center;
  }

  .sync-row .ant-btn { height: 32px; }
  .sync-row .filename-label { background: var(--task-soft); color: var(--task-muted); }

  @container (max-width: 480px) {
    .sync-intro { font-size: 13px; }
    .sync-form { padding: 10px; }
    .sync-add > .ant-btn,
    .sync-add > .ant-input,
    .sync-search > .ant-input-affix-wrapper { flex: 1 1 100%; }
    .sync-candidates .sync-row { grid-template-columns: minmax(0, 1fr); }
    .sync-candidates .ant-btn { justify-self: end; }
  }
</style>
