<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import {
  CloseOutlined, LeftOutlined, LoadingOutlined, RightOutlined, RotateRightOutlined,
  ZoomInOutlined, ZoomOutOutlined,
} from '@ant-design/icons-vue';

// The drawer owns the selection. IDs are Workshop indices, not positions in the filtered album.
const props = defineProps<{
  title: string;
  pictures: number[];
  selected: number;
  source: (id: number, signal: AbortSignal) => string | Promise<string | Blob>;
}>();
const emit = defineEmits<{ 'update:selected': [id: number]; close: [] }>();
const dialog = ref<HTMLDialogElement>();
const position = computed(() => props.pictures.indexOf(props.selected));
const multiple = computed(() => props.pictures.length > 1);
const src = ref('');
const loading = ref(true);
const failed = ref(false);
const retry = ref(0);
const zoom = ref(1);
const angle = ref(0);
const x = ref(0);
const y = ref(0);
let start: { id: number; x: number; y: number; left: number; top: number } | undefined;

function step(delta: number) {
  const count = props.pictures.length;
  if (count > 1) emit('update:selected', props.pictures[(position.value + delta + count) % count]!);
}
function reset() {
  start = undefined;
  zoom.value = 1;
  angle.value = x.value = y.value = 0;
}
function scale(delta: number) {
  zoom.value = Math.min(5, Math.max(1, zoom.value + delta));
  if (zoom.value === 1) x.value = y.value = 0;
}
function keydown(event: KeyboardEvent) {
  if (event.altKey || event.ctrlKey || event.metaKey) return;
  if (event.key === 'ArrowLeft') step(-1);
  else if (event.key === 'ArrowRight') step(1);
  else if (event.key === 'Escape') emit('close');
  else return;
  event.preventDefault();
}
function down(event: PointerEvent) {
  if (!event.isPrimary || event.button !== 0) return;
  (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
  start = { id: event.pointerId, x: event.clientX, y: event.clientY, left: x.value, top: y.value };
}
function move(event: PointerEvent) {
  if (!start || start.id !== event.pointerId || zoom.value === 1) return;
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  const limitX = rect.width * (zoom.value - 1) / 2;
  const limitY = rect.height * (zoom.value - 1) / 2;
  x.value = Math.max(-limitX, Math.min(limitX, start.left + event.clientX - start.x));
  y.value = Math.max(-limitY, Math.min(limitY, start.top + event.clientY - start.y));
}
function up(event: PointerEvent) {
  if (!start || start.id !== event.pointerId) return;
  const dx = event.clientX - start.x;
  const dy = event.clientY - start.y;
  start = undefined;
  if (zoom.value !== 1) return;
  if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) step(dx < 0 ? 1 : -1);
  else if (Math.hypot(dx, dy) < 9) {
    const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
    step(event.clientX < rect.left + rect.width / 2 ? -1 : 1);
  }
}
function fail() {
  loading.value = false;
  failed.value = true;
}
watch([() => props.selected, retry], async ([id], _, cleanup) => {
  reset();
  loading.value = true;
  failed.value = false;
  src.value = '';
  const controller = new AbortController();
  let objectURL = '';
  cleanup(() => {
    controller.abort();
    if (objectURL) URL.revokeObjectURL(objectURL);
  });
  try {
    const image = await props.source(id, controller.signal);
    if (controller.signal.aborted) return;
    if (typeof image === 'string') src.value = image;
    else src.value = objectURL = URL.createObjectURL(image);
    if (!src.value) fail();
  } catch (error) {
    if (controller.signal.aborted) return;
    console.warn('工坊原图加载失败', error);
    fail();
  }
}, { immediate: true });

// A native modal occupies the browser top layer, above both Ant drawers and their focus traps.
onMounted(() => dialog.value!.showModal());
onBeforeUnmount(() => dialog.value?.close());
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="workshop-lightbox" :aria-label="title" @keydown.stop="keydown" @cancel.prevent="emit('close')">
      <header>
        <strong>{{ title }}</strong>
        <span aria-live="polite">{{ position + 1 }} / {{ pictures.length }}</span>
        <button type="button" aria-label="关闭预览" title="关闭预览" autofocus @click="emit('close')"><CloseOutlined /></button>
      </header>
      <div class="stage" :class="{ panning: zoom > 1, multiple }" @pointerdown="down" @pointermove="move"
        @pointerup="up" @pointercancel="start = undefined" @wheel.prevent="scale($event.deltaY < 0 ? .25 : -.25)">
        <img v-if="src && !failed" :key="src" :src="src" :alt="`${title} · ${position + 1}`" draggable="false"
          referrerpolicy="no-referrer" :style="{ transform: `translate(${x}px,${y}px) scale(${zoom}) rotate(${angle}deg)` }"
          @load="loading = false" @error="fail" />
        <LoadingOutlined v-if="loading" class="loading" aria-label="加载中" />
        <button v-if="failed" class="retry" type="button" @pointerdown.stop @click="retry++">加载失败，重试</button>
      </div>
      <template v-if="multiple">
        <button class="nav prev" type="button" aria-label="上一张" title="上一张" @click="step(-1)"><LeftOutlined /></button>
        <button class="nav next" type="button" aria-label="下一张" title="下一张" @click="step(1)"><RightOutlined /></button>
      </template>
      <footer>
        <button type="button" aria-label="缩小" title="缩小" :disabled="zoom <= 1" @click="scale(-.5)"><ZoomOutOutlined /></button>
        <button type="button" class="percent" aria-label="重置视图" title="重置视图" @click="reset">{{ Math.round(zoom * 100) }}%</button>
        <button type="button" aria-label="放大" title="放大" :disabled="zoom >= 5" @click="scale(.5)"><ZoomInOutlined /></button>
        <button type="button" aria-label="旋转" title="旋转" @click="angle += 90"><RotateRightOutlined /></button>
      </footer>
    </dialog>
  </Teleport>
</template>

<style scoped>
.workshop-lightbox {
  position: fixed; inset: 0; box-sizing: border-box; margin: 0; padding: 0; border: 0;
  width: 100%; height: 100%; max-width: none; max-height: none; overflow: hidden;
  color: #fff; background: #0a0b0e; user-select: none; overscroll-behavior: contain;
}
.workshop-lightbox[open] { display: grid; grid-template-rows: auto minmax(0, 1fr) auto; }
.workshop-lightbox::backdrop { background: #0a0b0e; }
header, footer { display: flex; align-items: center; gap: 8px; padding: 6px 14px; font-size: 14px; }
header { padding-top: max(6px, env(safe-area-inset-top)); }
header strong { flex: 1; min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; font-weight: 500; }
header span { color: #c5c9cf; font-variant-numeric: tabular-nums; }
footer { justify-content: center; padding-bottom: max(6px, env(safe-area-inset-bottom)); }
button { display: grid; place-items: center; width: 44px; height: 44px; padding: 0; border: 0; border-radius: 50%; color: white; background: transparent; cursor: pointer; font-size: 20px; }
button:disabled { opacity: .35; cursor: default; }
button:focus-visible { outline: 2px solid #7ebaff; }
.nav { position: absolute; top: 50%; transform: translateY(-50%); background: #171a20b8; box-shadow: inset 0 0 0 1px #ffffff38; }
.prev { left: max(10px, env(safe-area-inset-left)); }
.next { right: max(10px, env(safe-area-inset-right)); }
button:hover:not(:disabled) { background: #42464ef0; }
.stage { display: grid; place-items: center; position: relative; overflow: hidden; min-width: 0; touch-action: none; }
.stage.multiple { cursor: pointer; }
.stage.panning { cursor: grab; }
.stage.panning:active { cursor: grabbing; }
.stage img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; pointer-events: none; }
.loading { position: absolute; font-size: 26px; }
.percent, .retry { width: 60px; border-radius: 6px; font-size: 14px; font-variant-numeric: tabular-nums; }
.retry { width: auto; padding-inline: 12px; background: #34373d; }
</style>
