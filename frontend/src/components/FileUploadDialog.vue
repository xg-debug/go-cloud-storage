<template>
  <el-dialog
    v-model="dialogVisible"
    title="文件上传"
    width="560px"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <!-- Drop zone -->
    <div
      class="drop-zone"
      :class="{ dragging: isDragging }"
      @dragover.prevent="isDragging = true"
      @dragleave.prevent="isDragging = false"
      @drop.prevent="onDrop"
    >
      <el-icon :size="48"><Upload /></el-icon>
      <p>将文件或文件夹拖拽到此处 或</p>
      <div class="drop-actions">
        <el-button type="primary" link @click="triggerSelect">选择本地文件</el-button>
        <span class="drop-sep">|</span>
        <el-button type="primary" link @click="triggerSelectFolder">选择文件夹</el-button>
      </div>
      <span class="drop-hint">支持多选与文件夹递归上传（保留目录结构），大文件自动分片</span>
      <input
        type="file"
        ref="uploadInputRef"
        multiple
        style="display: none"
        @change="onSelectFiles"
      />
      <input
        type="file"
        ref="folderInputRef"
        webkitdirectory
        multiple
        style="display: none"
        @change="onSelectFolders"
      />
    </div>

    <div class="conflict-row">
      <span class="conflict-label">同名文件处理：</span>
      <el-radio-group v-model="conflictStrategy" size="small">
        <el-radio-button value="rename">保留两者</el-radio-button>
        <el-radio-button value="skip">跳过</el-radio-button>
        <el-radio-button value="fail">报错提示</el-radio-button>
      </el-radio-group>
    </div>

    <!-- Queue preview -->
    <div v-if="pendingEntries.length > 0" class="pending-preview">
      <div class="pp-head">待添加文件 ({{ pendingEntries.length }})</div>
      <div class="pp-list">
        <div v-for="(item, i) in pendingEntries" :key="i" class="pp-item">
          <el-icon :size="18" color="var(--cb-text-muted)"><Document /></el-icon>
          <span class="pp-name" :title="item.relativePath">{{ item.relativePath }}</span>
          <span class="pp-size">{{ formatSize(item.file.size) }}</span>
        </div>
      </div>
    </div>

    <template #footer>
      <el-button @click="handleClose">关闭</el-button>
      <el-button type="primary" :loading="preparing" @click="confirmUpload" :disabled="pendingEntries.length === 0">
        添加到上传队列 ({{ pendingEntries.length }})
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { useStore } from 'vuex'
import { ElMessage } from 'element-plus'
import { Upload, Document } from '@element-plus/icons-vue'
import { formatSize } from '@/utils/format'
import { ensureFolderPath } from '@/api/file'
import { extractInputEntries, extractDroppedEntries, collectUniqueDirPaths } from '@/utils/folderDrop'

const store = useStore()

const props = defineProps({
  modelValue: { type: Boolean, required: true },
  parentId: { type: String, required: true, default: '' }
})

const currentParentId = ref(props.parentId)
watch(() => props.parentId, (v) => { currentParentId.value = v })

const emit = defineEmits(['update:modelValue', 'success'])

const dialogVisible = computed({
  get: () => props.modelValue,
  set: val => emit('update:modelValue', val)
})

const uploadInputRef = ref(null)
const folderInputRef = ref(null)
const pendingEntries = ref([])
const isDragging = ref(false)
const preparing = ref(false)
const conflictStrategy = ref('rename')

function triggerSelect() { uploadInputRef.value.click() }
function triggerSelectFolder() { folderInputRef.value.click() }

function onSelectFiles(e) {
  const entries = extractInputEntries(e.target.files)
  e.target.value = ''
  addEntries(entries)
}

function onSelectFolders(e) {
  const entries = extractInputEntries(e.target.files)
  e.target.value = ''
  addEntries(entries)
}

async function onDrop(e) {
  isDragging.value = false
  try {
    const entries = await extractDroppedEntries(e.dataTransfer)
    addEntries(entries)
  } catch (err) {
    ElMessage.error(err?.message || '读取拖拽文件失败')
  }
}

function addEntries(entries) {
  for (const item of entries) {
    if (!item?.file || item.file.size === 0) continue
    const exists = pendingEntries.value.find(
      p => p.relativePath === item.relativePath && p.file.size === item.file.size
    )
    if (!exists) pendingEntries.value.push(item)
  }
}

async function confirmUpload() {
  if (pendingEntries.value.length === 0 || preparing.value) return
  preparing.value = true
  try {
    const dirPaths = collectUniqueDirPaths(pendingEntries.value)
    const dirMap = {}
    for (const dirPath of dirPaths) {
      const res = await ensureFolderPath(currentParentId.value, dirPath)
      if (!res?.folderId) {
        throw new Error(`创建目录失败: ${dirPath}`)
      }
      dirMap[dirPath] = res.folderId
    }
    const queueItems = pendingEntries.value.map(item => ({
      file: item.file,
      parentId: item.dirPath ? dirMap[item.dirPath] : currentParentId.value,
      relativePath: item.relativePath,
      conflictStrategy: conflictStrategy.value
    }))
    store.dispatch('upload/addToQueue', {
      files: queueItems,
      parentId: currentParentId.value,
      conflictStrategy: conflictStrategy.value
    })
    ElMessage.success(`已添加 ${queueItems.length} 个文件到上传队列`)
    emit('success')
    dialogVisible.value = false
    pendingEntries.value = []
  } catch (err) {
    ElMessage.error(err?.message || '准备上传目录失败')
  } finally {
    preparing.value = false
  }
}

function handleClose() {
  if (pendingEntries.value.length > 0) {
    pendingEntries.value = []
  }
  dialogVisible.value = false
}
</script>

<style scoped>
.drop-zone {
  border: 2px dashed var(--cb-line);
  padding: 40px 24px;
  text-align: center;
  cursor: pointer;
  transition: all var(--cb-transition);
  border-radius: var(--cb-radius-lg);
  background: var(--cb-surface-muted);
}
.drop-zone:hover,
.drop-zone.dragging {
  border-color: var(--cb-primary);
  background: var(--cb-primary-light);
}
.drop-zone .el-icon { color: var(--cb-primary); }
.drop-zone p { margin: 14px 0 6px; color: var(--cb-text-soft); font-size: 15px; }
.drop-actions { display: inline-flex; align-items: center; gap: 8px; }
.drop-sep { color: var(--cb-line); font-size: 13px; }
.drop-hint { font-size: 12px; color: var(--cb-text-muted); display: block; margin-top: 8px; }

.conflict-row {
  margin-top: 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  color: var(--cb-text-secondary);
}

.pending-preview {
  margin-top: 14px;
  border: 1px solid var(--cb-border);
  border-radius: var(--cb-radius);
  max-height: 200px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
.pp-head {
  font-size: 12px;
  font-weight: 600;
  color: var(--cb-text-secondary);
  padding: 8px 12px;
  border-bottom: 1px solid var(--cb-border-light);
  background: var(--cb-bg-alt);
}
.pp-list { flex: 1; overflow-y: auto; padding: 4px; }
.pp-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: var(--cb-radius-sm);
  font-size: 13px;
}
.pp-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--cb-text);
}
.pp-size { color: var(--cb-text-muted); font-size: 12px; flex-shrink: 0; }
</style>
