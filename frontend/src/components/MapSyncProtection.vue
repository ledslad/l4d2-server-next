<script setup lang="ts">
  import { computed, onMounted, ref, watch } from 'vue';
  import { message } from 'ant-design-vue';
  import { api, type MapSyncProtection, type MapSyncProtectionCandidate } from '../services/api';
  import MapSyncAllowlist from './MapSyncAllowlist.vue';

  const settings = ref<MapSyncProtection>();
  const showApproval = ref(false);
  const loading = ref(false);
  const saving = ref(false);
  const searching = ref(false);
  const formOpen = ref(false);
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
    return rules.value.filter((rule) => rule.toLowerCase().includes(query));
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
    if (!query || searching.value) return;
    const request = ++previewRequest;
    searching.value = true;
    previewError.value = '';
    try {
      const matches = await api.previewMapSyncProtection(query);
      if (request === previewRequest) candidates.value = matches;
    } catch (cause) {
      if (request === previewRequest) previewError.value = (cause as Error).message;
    } finally {
      if (request === previewRequest) searching.value = false;
    }
  }

  async function save(next: string[], added?: string) {
    if (!settings.value || saving.value || loading.value) return;
    saving.value = true;
    error.value = '';
    try {
      settings.value = await api.setMapSyncProtection({ rules: next, revision: settings.value.revision });
      if (added) {
        if (search.value) {
          search.value = '';
          await Promise.resolve();
        }
        page.value = Math.floor(settings.value.rules.indexOf(added) / pageSize) + 1;
        input.value = '';
        formOpen.value = false;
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
      <a-button :loading="loading" :disabled="saving" @click="load">刷新</a-button>
    </div>

    <a-alert v-if="error" :message="error" type="error" show-icon />
    <template v-if="settings">
      <div class="flex flex-wrap items-center gap-2">
        <a-input v-model:value="search" allow-clear class="!w-full sm:!w-80" placeholder="搜索文件名或工坊 ID" aria-label="搜索保护名单" />
        <a-button
          type="primary"
          :disabled="loading || saving"
          :aria-expanded="formOpen"
          aria-controls="map-sync-protection-form"
          @click="formOpen = !formOpen"
        >{{ formOpen ? '收起添加' : '添加保护' }}</a-button>
      </div>

      <form
        v-if="formOpen"
        id="map-sync-protection-form"
        class="space-y-3 rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-gray-700 dark:bg-gray-800"
        @submit.prevent="preview"
      >
        <label for="map-sync-protection-input" class="block text-sm font-medium">工坊 ID 或 VPK 文件名</label>
        <div class="flex gap-2">
          <a-input id="map-sync-protection-input" v-model:value="input" placeholder="例如 3846650043 或 my-mod.vpk" />
          <a-button html-type="submit" :loading="searching" :disabled="!input.trim() || saving">查看匹配</a-button>
        </div>
        <a-alert v-if="previewError" :message="previewError" type="error" />
        <ul v-if="candidates.length" class="m-0 list-none divide-y divide-gray-200 pl-0 dark:divide-gray-700" aria-live="polite">
          <li v-for="candidate in candidates" :key="candidate.value" class="flex flex-wrap items-center justify-between gap-2 py-2">
            <div class="min-w-0 wrap-anywhere">
              <div class="font-medium">{{ candidate.value }}</div>
              <div class="text-xs text-gray-500 dark:text-gray-400">
                {{ ruleLabel(candidate.value) }}
                <template v-if="candidate.matches.length">
                  · {{ candidate.matches.slice(0, 3).map((match) => match.filename).join('、') }}
                  <template v-if="candidate.matches.length > 3">等 {{ candidate.matches.length }} 个文件</template>
                </template>
                <template v-else> · 当前服务器无匹配，可以先保存</template>
              </div>
            </div>
            <a-button
              type="primary"
              :disabled="saving || loading || exists(candidate.value)"
              @click="save([...rules, candidate.value], candidate.value)"
            >{{ exists(candidate.value) ? '已保护' : '加入保护' }}</a-button>
          </li>
        </ul>
      </form>

      <ul v-if="pageRows.length" class="m-0 list-none divide-y divide-gray-100 rounded-lg border border-gray-200 pl-0 dark:divide-gray-800 dark:border-gray-700">
        <li v-for="rule in pageRows" :key="rule" class="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
          <div class="min-w-0 wrap-anywhere">
            <div class="font-medium">{{ rule }}</div>
            <div class="text-xs text-gray-500 dark:text-gray-400">{{ ruleLabel(rule) }}</div>
          </div>
          <a-button size="small" type="text" :disabled="saving || loading" :aria-label="'取消保护 ' + rule" @click="save(rules.filter((item) => item !== rule))">取消保护</a-button>
        </li>
      </ul>
      <a-empty v-else :description="search.trim() ? '没有符合搜索条件的条目' : '暂未添加保护规则'" />

      <div class="flex flex-wrap items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400">
        <span>共 {{ filtered.length }} 条</span>
        <a-pagination v-if="filtered.length > pageSize" v-model:current="page" size="small" :total="filtered.length" :page-size="pageSize" :show-size-changer="false" />
      </div>

      <a-collapse v-if="showApproval" ghost>
        <a-collapse-panel key="approval" header="已有的下载许可设置">
          <MapSyncAllowlist />
        </a-collapse-panel>
      </a-collapse>
    </template>
  </section>
</template>
