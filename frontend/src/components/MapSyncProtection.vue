<script setup lang="ts">
  import { computed, onMounted, ref, watch } from 'vue';
  import { message } from 'ant-design-vue';
  import { api, type MapSyncProtection, type MapSyncProtectionCandidate, type MapSyncProtectionDetails } from '../services/api';
  import MapSyncAllowlist from './MapSyncAllowlist.vue';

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
  <section class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="m-0 text-sm text-gray-500 dark:text-gray-400">
        使用当前服务器同步时，LytVPK 会保留名单中的文件，并跳过对应的下载、替换和旧图清理。
      </p>
      <a-button :loading="loading" :disabled="saving || searching" @click="load">刷新</a-button>
    </div>

    <a-alert v-if="error" :message="error" type="error" show-icon />
    <template v-if="settings">
      <form
        id="map-sync-protection-form"
        class="space-y-3 rounded-xl border border-gray-200 bg-gray-50 p-3 dark:border-gray-700 dark:bg-gray-800/60"
        @submit.prevent="preview"
      >
        <div class="flex gap-2">
          <a-input id="map-sync-protection-input" v-model:value="input" aria-label="工坊 ID 或 VPK 文件名" placeholder="输入工坊 ID 或 VPK 文件名" :disabled="saving || loading" />
          <a-button type="primary" html-type="submit" :loading="searching" :disabled="!input.trim() || saving || loading">添加保护</a-button>
        </div>
        <a-alert v-if="previewError" :message="previewError" type="warning" />
        <ul v-if="candidates.length" class="m-0 list-none divide-y divide-gray-200 pl-0 dark:divide-gray-700" aria-live="polite">
          <li v-for="candidate in candidates" :key="candidate.value" class="flex flex-wrap items-center justify-between gap-2 py-2">
            <div class="min-w-0 wrap-anywhere">
              <div class="font-medium">{{ candidateDetails(candidate)?.title || candidateDetails(candidate)?.filename || candidate.value }}</div>
              <div class="text-xs text-gray-500 dark:text-gray-400">
                {{ ruleLabel(candidate.value) }} · {{ candidate.value }}
                <template v-if="candidateDetails(candidate)?.filename && candidateDetails(candidate)?.filename !== candidate.value"> · {{ candidateDetails(candidate)?.filename }}</template>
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

      <div class="overflow-hidden rounded-xl border border-gray-200 dark:border-gray-700">
        <div v-if="rules.length" class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-100 px-3 py-2 dark:border-gray-800">
          <span class="text-sm font-medium">已保护 <span class="ml-1 tabular-nums text-gray-500">{{ rules.length }}</span></span>
          <a-input v-model:value="search" allow-clear class="!w-full sm:!w-72" placeholder="搜索已保护条目" aria-label="搜索保护名单" />
        </div>
        <ul v-if="pageRows.length" class="m-0 list-none divide-y divide-gray-100 pl-0 dark:divide-gray-800">
          <li v-for="rule in pageRows" :key="rule" class="flex flex-wrap items-center justify-between gap-2 px-3 py-3">
            <div class="min-w-0 wrap-anywhere">
              <div class="font-medium">{{ settings.details?.[rule]?.title || settings.details?.[rule]?.filename || rule }}</div>
              <div class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
                {{ ruleLabel(rule) }}<template v-if="settings.details?.[rule]?.title || settings.details?.[rule]?.filename"> · {{ rule }}</template>
                <template v-if="settings.details?.[rule]?.filename && settings.details[rule]?.filename !== rule"> · {{ settings.details[rule]?.filename }}</template>
              </div>
            </div>
            <a-button size="small" type="text" :disabled="saving || loading || searching" :aria-label="'取消保护 ' + rule" @click="save(rules.filter((item) => item !== rule))">取消保护</a-button>
          </li>
        </ul>
        <p v-else class="m-0 px-3 py-5 text-sm text-gray-500 dark:text-gray-400">{{ search.trim() ? '没有符合搜索条件的条目' : '暂未添加保护规则' }}</p>
        <div v-if="filtered.length > pageSize" class="border-t border-gray-100 px-3 py-2 dark:border-gray-800">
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
