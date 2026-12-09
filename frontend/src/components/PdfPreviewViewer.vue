<template>
  <div class="pdf-viewer">
    <div v-if="fallbackMode" class="pdf-fallback-wrap">
      <div class="pdf-fallback-bar">
        <span>{{ fallbackReason || '当前使用浏览器原生 PDF 预览' }}</span>
        <div class="pdf-fallback-actions">
          <el-button size="small" link type="primary" @click="retryEnhanced">使用增强预览</el-button>
        </div>
      </div>
      <iframe :src="fallbackUrl || url" class="preview-frame" />
    </div>

    <template v-else>
      <div class="pdf-toolbar">
        <div class="pdf-toolbar-group">
          <el-button size="small" :disabled="currentPage <= 1 || docLoading" @click="goToPage(currentPage - 1)">上一页</el-button>
          <span class="pdf-page-indicator">
            <input
              v-model.number="pageInput"
              type="number"
              class="pdf-page-input"
              min="1"
              :max="totalPages || 1"
              :disabled="docLoading || totalPages <= 0"
              aria-label="当前页码"
              @keyup.enter="commitPageInput"
              @blur="commitPageInput"
            />
            <span>/ {{ totalPages || '-' }}</span>
          </span>
          <el-button size="small" :disabled="currentPage >= totalPages || docLoading" @click="goToPage(currentPage + 1)">下一页</el-button>
        </div>

        <div class="pdf-toolbar-group">
          <el-button size="small" :disabled="scale <= 0.75 || docLoading" title="缩小" @click="adjustScale(-0.15)">-</el-button>
          <span class="pdf-zoom-label">{{ Math.round(scale * 100) }}%</span>
          <el-button size="small" :disabled="scale >= 2.0 || docLoading" title="放大" @click="adjustScale(0.15)">+</el-button>
        </div>

        <div v-if="hitTotal > 0" class="pdf-toolbar-group pdf-hit-group">
          <span class="pdf-hit-counter">本页命中 {{ activeHitIndex + 1 }} / {{ hitTotal }}</span>
          <el-button size="small" :disabled="hitTotal <= 1" @click="prevHit">上一处</el-button>
          <el-button size="small" :disabled="hitTotal <= 1" @click="nextHit">下一处</el-button>
        </div>

        <div class="pdf-toolbar-group pdf-toolbar-right">
          <el-button size="small" link @click="switchToNative">原生预览</el-button>
        </div>
      </div>

      <div ref="stageRef" class="pdf-stage" v-loading="docLoading || pageRendering" element-loading-text="正在渲染 PDF 页面…">
        <div v-if="pageWidth > 0" class="pdf-page-canvas-wrap" :style="{ width: `${pageWidth}px`, height: `${pageHeight}px` }">
          <canvas ref="canvasRef" class="pdf-canvas" />
          <div class="pdf-hl-layer" aria-hidden="true">
            <div
              v-for="(box, idx) in highlightBoxes"
              :key="idx"
              class="pdf-hl-box"
              :class="{ 'is-active': box.hitIndex === activeHitIndex }"
              :style="{
                left: `${box.left}px`,
                top: `${box.top}px`,
                width: `${box.width}px`,
                height: `${box.height}px`
              }"
            />
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup>
import { ref, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { findHighlightRanges } from '@/utils/previewHighlight'

const props = defineProps({
  url: { type: String, required: true },
  fallbackUrl: { type: String, default: '' },
  initialPage: { type: Number, default: 1 },
  highlightQuery: { type: String, default: '' },
  highlightText: { type: String, default: '' }
})

const emit = defineEmits(['hits-change'])

const stageRef = ref(null)
const canvasRef = ref(null)
const docLoading = ref(false)
const pageRendering = ref(false)
const fallbackMode = ref(false)
const fallbackReason = ref('')
const totalPages = ref(0)
const currentPage = ref(1)
const pageInput = ref(1)
const scale = ref(1.0)
const pageWidth = ref(0)
const pageHeight = ref(0)
const highlightBoxes = ref([])
const hitTotal = ref(0)
const activeHitIndex = ref(0)

let pdfjsLib = null
let pdfDoc = null
let activeRenderTask = null
let loadVersion = 0
let renderVersion = 0
let userAdjustedScale = false

function emitHits() {
  emit('hits-change', {
    total: hitTotal.value,
    current: hitTotal.value > 0 ? activeHitIndex.value : 0,
    page: currentPage.value
  })
}

async function ensurePdfJs() {
  if (pdfjsLib) return pdfjsLib
  const mod = await import('pdfjs-dist/legacy/build/pdf')
  const lib = mod?.default || mod
  const baseUrl = process.env.BASE_URL || '/'
  if (lib?.GlobalWorkerOptions) {
    lib.GlobalWorkerOptions.workerSrc = `${baseUrl}pdfjs/pdf.worker.min.js`
  }
  pdfjsLib = lib
  return pdfjsLib
}

async function cleanupDocument() {
  if (activeRenderTask) {
    try { activeRenderTask.cancel() } catch {}
    activeRenderTask = null
  }
  if (pdfDoc) {
    try { await pdfDoc.destroy() } catch {}
    pdfDoc = null
  }
}

function clampPage(num) {
  const n = Math.floor(Number(num) || 1)
  if (totalPages.value <= 0) return Math.max(1, n)
  return Math.max(1, Math.min(totalPages.value, n))
}

function computeHighlightBoxes(textContent, viewport, lib) {
  const items = Array.isArray(textContent?.items) ? textContent.items : []
  if (!items.length || (!props.highlightQuery && !props.highlightText)) {
    return { boxes: [], total: 0, initialIndex: 0 }
  }

  let pageText = ''
  const entries = []
  for (const item of items) {
    const str = String(item?.str || '')
    if (!str) continue
    if (pageText.length > 0 && !pageText.endsWith(' ') && !str.startsWith(' ')) {
      pageText += ' '
    }
    const start = pageText.length
    pageText += str
    entries.push({ item, start, end: pageText.length })
  }

  if (!pageText) return { boxes: [], total: 0, initialIndex: 0 }
  const { ranges, anchorIndex } = findHighlightRanges(pageText, props.highlightQuery, props.highlightText)
  if (!ranges.length) return { boxes: [], total: 0, initialIndex: 0 }

  const boxes = []
  ranges.forEach(([rStart, rEnd], hitIndex) => {
    for (const entry of entries) {
      if (entry.end <= rStart || entry.start >= rEnd) continue
      const len = entry.item.str.length
      if (!len) continue

      const overlapStart = Math.max(rStart, entry.start)
      const overlapEnd = Math.min(rEnd, entry.end)
      const startRatio = Math.max(0, (overlapStart - entry.start) / len)
      const endRatio = Math.min(1, (overlapEnd - entry.start) / len)

      const tx = lib.Util.transform(viewport.transform, entry.item.transform)
      const fontHeight = Math.hypot(tx[2], tx[3]) || Math.hypot(tx[0], tx[1]) || ((entry.item.height || 12) * viewport.scale) || 12
      const itemWidth = (Number(entry.item.width) > 0 ? Number(entry.item.width) * viewport.scale : fontHeight * len * 0.55)
      if (!Number.isFinite(itemWidth) || itemWidth <= 0 || !Number.isFinite(fontHeight) || fontHeight <= 0) continue

      const left = tx[4] + itemWidth * startRatio
      const width = Math.max(4, itemWidth * Math.max(0.05, endRatio - startRatio))
      const top = tx[5] - fontHeight * 0.9
      const height = Math.max(10, fontHeight * 1.15)
      boxes.push({ left, top, width, height, hitIndex })
    }
  })

  if (!boxes.length) return { boxes: [], total: 0, initialIndex: 0 }
  return { boxes, total: ranges.length, initialIndex: anchorIndex }
}

async function scrollActiveHitIntoView() {
  await nextTick()
  const stage = stageRef.value
  if (!stage) return
  const activeEl = stage.querySelector('.pdf-hl-box.is-active')
  if (activeEl) {
    activeEl.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' })
  }
}

async function renderPage(pageNum) {
  if (!pdfDoc || fallbackMode.value) return
  const myRender = ++renderVersion
  if (activeRenderTask) {
    try { activeRenderTask.cancel() } catch {}
    activeRenderTask = null
  }

  const targetPage = clampPage(pageNum)
  currentPage.value = targetPage
  pageInput.value = targetPage
  pageRendering.value = true
  highlightBoxes.value = []
  hitTotal.value = 0
  activeHitIndex.value = 0

  try {
    const lib = await ensurePdfJs()
    const page = await pdfDoc.getPage(targetPage)
    if (myRender !== renderVersion) return

    if (!userAdjustedScale && stageRef.value) {
      const baseViewport = page.getViewport({ scale: 1 })
      const availableWidth = Math.max(320, stageRef.value.clientWidth - 40)
      if (baseViewport.width > 0) {
        const fitScale = Math.max(0.75, Math.min(1.5, Number((availableWidth / baseViewport.width).toFixed(2))))
        scale.value = fitScale
      }
    }

    const viewport = page.getViewport({ scale: scale.value })
    pageWidth.value = Math.ceil(viewport.width)
    pageHeight.value = Math.ceil(viewport.height)
    await nextTick()
    if (myRender !== renderVersion) return

    const canvas = canvasRef.value
    if (!canvas) return
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    canvas.width = Math.ceil(viewport.width * dpr)
    canvas.height = Math.ceil(viewport.height * dpr)
    canvas.style.width = `${Math.ceil(viewport.width)}px`
    canvas.style.height = `${Math.ceil(viewport.height)}px`

    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('canvas context unavailable')
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)

    const task = page.render({ canvasContext: ctx, viewport })
    activeRenderTask = task
    await task.promise
    if (myRender !== renderVersion) return
    activeRenderTask = null

    const textContent = await page.getTextContent()
    if (myRender !== renderVersion) return

    const { boxes, total, initialIndex } = computeHighlightBoxes(textContent, viewport, lib)
    highlightBoxes.value = boxes
    hitTotal.value = total
    activeHitIndex.value = total > 0 ? Math.min(initialIndex, total - 1) : 0
    emitHits()
    if (total > 0) {
      await scrollActiveHitIntoView()
    } else if (stageRef.value) {
      stageRef.value.scrollTop = 0
    }
  } catch (err) {
    if (err?.name === 'RenderingCancelledException' || myRender !== renderVersion) return
    fallbackMode.value = true
    fallbackReason.value = '增强预览渲染失败，已切换至浏览器原生预览'
    hitTotal.value = 0
    activeHitIndex.value = 0
    emitHits()
  } finally {
    if (myRender === renderVersion) {
      pageRendering.value = false
    }
  }
}

async function loadDocument() {
  if (!props.url) return
  const myLoad = ++loadVersion
  fallbackMode.value = false
  fallbackReason.value = ''
  docLoading.value = true
  userAdjustedScale = false
  scale.value = 1.0
  totalPages.value = 0
  highlightBoxes.value = []
  hitTotal.value = 0
  activeHitIndex.value = 0

  await cleanupDocument()
  if (myLoad !== loadVersion) return

  try {
    const lib = await ensurePdfJs()
    const baseUrl = process.env.BASE_URL || '/'
    const loadingTask = lib.getDocument({
      url: props.url,
      withCredentials: true,
      cMapUrl: `${baseUrl}pdfjs/cmaps/`,
      cMapPacked: true
    })
    const doc = await loadingTask.promise
    if (myLoad !== loadVersion) {
      try { await doc.destroy() } catch {}
      return
    }
    pdfDoc = doc
    totalPages.value = doc.numPages || 1
    docLoading.value = false
    await renderPage(clampPage(props.initialPage || 1))
  } catch {
    if (myLoad !== loadVersion) return
    docLoading.value = false
    fallbackMode.value = true
    fallbackReason.value = '增强预览加载失败，已切换至浏览器原生预览'
    currentPage.value = Math.max(1, Number(props.initialPage) || 1)
    emitHits()
  }
}

function goToPage(pageNum) {
  const target = clampPage(pageNum)
  if (target === currentPage.value && pageWidth.value > 0) return
  renderPage(target)
}

function commitPageInput() {
  goToPage(pageInput.value)
}

function adjustScale(delta) {
  userAdjustedScale = true
  const next = Math.max(0.75, Math.min(2.0, Number((scale.value + delta).toFixed(2))))
  if (next === scale.value) return
  scale.value = next
  renderPage(currentPage.value)
}

function prevHit() {
  if (hitTotal.value <= 1) return
  activeHitIndex.value = (activeHitIndex.value - 1 + hitTotal.value) % hitTotal.value
  emitHits()
  scrollActiveHitIntoView()
}

function nextHit() {
  if (hitTotal.value <= 1) return
  activeHitIndex.value = (activeHitIndex.value + 1) % hitTotal.value
  emitHits()
  scrollActiveHitIntoView()
}

function switchToNative() {
  fallbackMode.value = true
  fallbackReason.value = '已切换至浏览器原生 PDF 预览'
  hitTotal.value = 0
  activeHitIndex.value = 0
  emitHits()
}

function retryEnhanced() {
  loadDocument()
}

defineExpose({
  goToPage,
  prevHit,
  nextHit
})

watch(() => props.url, () => {
  loadDocument()
})

watch(() => props.initialPage, page => {
  if (!pdfDoc || fallbackMode.value) return
  const target = clampPage(page || 1)
  if (target !== currentPage.value) renderPage(target)
})

watch(() => [props.highlightQuery, props.highlightText], () => {
  if (!pdfDoc || fallbackMode.value) return
  renderPage(currentPage.value)
})

onMounted(() => {
  loadDocument()
})

onUnmounted(() => {
  ++loadVersion
  ++renderVersion
  cleanupDocument()
})
</script>

<style scoped>
.pdf-viewer {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--cb-border-light);
  border-radius: var(--cb-radius);
  background: var(--cb-bg);
  overflow: hidden;
}
.pdf-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 8px 12px;
  background: var(--cb-surface);
  border-bottom: 1px solid var(--cb-border-light);
}
.pdf-toolbar-group {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.pdf-toolbar-right {
  margin-left: auto;
}
.pdf-page-indicator {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: var(--cb-text-secondary);
}
.pdf-page-input {
  width: 46px;
  height: 24px;
  padding: 0 4px;
  border: 1px solid var(--cb-border);
  border-radius: 5px;
  background: var(--cb-bg-alt);
  color: var(--cb-text);
  font-size: 12px;
  text-align: center;
}
.pdf-zoom-label {
  min-width: 42px;
  text-align: center;
  font-size: 12px;
  color: var(--cb-text-secondary);
}
.pdf-hit-counter {
  font-size: 12px;
  font-weight: 600;
  color: var(--cb-primary);
}
.pdf-stage {
  height: 500px;
  overflow: auto;
  padding: 16px;
  display: flex;
  justify-content: center;
  align-items: flex-start;
  background: var(--cb-bg-alt);
}
.pdf-page-canvas-wrap {
  position: relative;
  box-shadow: var(--cb-shadow-md);
  background: #fff;
  flex-shrink: 0;
}
.pdf-canvas {
  display: block;
}
.pdf-hl-layer {
  position: absolute;
  inset: 0;
  pointer-events: none;
}
.pdf-hl-box {
  position: absolute;
  border-radius: 3px;
  background: rgba(250, 204, 21, .34);
  transition: background-color .15s ease, outline-color .15s ease;
}
.pdf-hl-box.is-active {
  background: rgba(249, 115, 22, .36);
  outline: 2px solid rgba(234, 88, 12, .85);
}
.pdf-fallback-wrap {
  display: flex;
  flex-direction: column;
}
.pdf-fallback-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 12px;
  background: var(--cb-bg-alt);
  border-bottom: 1px solid var(--cb-border-light);
  font-size: 12px;
  color: var(--cb-text-secondary);
}
.preview-frame {
  width: 100%;
  height: 520px;
  border: 0;
}
</style>
