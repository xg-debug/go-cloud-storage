<template>
  <div class="share-link-page">
    <div class="share-card">
      <div v-if="loading" class="state-container">
        <el-icon class="is-loading" :size="40" color="var(--cb-primary)"><Loading /></el-icon>
        <p>正在加载分享信息...</p>
      </div>

      <div v-else-if="error" class="state-container">
        <div class="state-icon state-icon-error"><el-icon :size="28" color="var(--cb-danger)"><CircleCloseFilled /></el-icon></div>
        <h3>无法访问</h3>
        <p class="error-text">{{ error }}</p>
      </div>

      <div v-else-if="needCode" class="state-container">
        <div class="state-icon state-icon-lock"><el-icon :size="28" color="var(--cb-warning)"><Lock /></el-icon></div>
        <h3>请输入提取码</h3>
        <p class="hint-text">此分享受提取码保护</p>
        <div class="code-input-wrapper">
          <el-input v-model="extractCode" placeholder="请输入提取码" maxlength="20" @keyup.enter="verifyCode" size="large">
            <template #append><el-button @click="verifyCode" :loading="verifying">提取文件</el-button></template>
          </el-input>
        </div>
      </div>

      <!-- Folder share view -->
      <div v-else-if="shareInfo && shareInfo.isDir" class="folder-share-container">
        <div class="file-header">
          <div class="file-icon">
            <el-icon :size="48" color="#F59E0B"><Folder /></el-icon>
          </div>
          <div class="file-details">
            <h2 class="file-name" :title="shareInfo.fileName">{{ shareInfo.fileName }}</h2>
            <div class="file-meta">
              <span>文件夹分享</span>
              <span class="dot">&middot;</span>
              <span>当前目录 {{ folderTotal }} 项</span>
            </div>
          </div>
        </div>

        <div class="breadcrumb-bar" v-if="breadcrumbs.length > 0">
          <template v-for="(crumb, idx) in breadcrumbs" :key="crumb.id">
            <span
              class="crumb-item"
              :class="{ active: idx === breadcrumbs.length - 1 }"
              @click="idx < breadcrumbs.length - 1 && openFolder(crumb.id)"
            >
              {{ crumb.name }}
            </span>
            <span v-if="idx < breadcrumbs.length - 1" class="crumb-sep">/</span>
          </template>
        </div>

        <div class="folder-table-wrap" v-loading="folderLoading">
          <el-table :data="folderItems" row-key="id" empty-text="此文件夹为空">
            <el-table-column width="44">
              <template #default="{ row }">
                <el-icon :size="20" :color="getFileIconColor(row.fileType)">
                  <component :is="getFileIcon(row.fileType)" />
                </el-icon>
              </template>
            </el-table-column>
            <el-table-column label="名称" min-width="260" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="entry-name" :class="{ 'is-folder': row.isDir }" @click="row.isDir ? openFolder(row.id) : (row.canPreview && handlePreviewItem(row))">
                  {{ row.name }}
                </span>
              </template>
            </el-table-column>
            <el-table-column label="大小" width="110">
              <template #default="{ row }">{{ row.isDir ? '-' : (row.sizeStr || formatSize(row.size)) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="150" align="right">
              <template #default="{ row }">
                <template v-if="row.isDir">
                  <el-button size="small" link type="primary" @click="openFolder(row.id)">打开</el-button>
                </template>
                <template v-else>
                  <el-button v-if="row.canPreview" size="small" link @click="handlePreviewItem(row)">预览</el-button>
                  <el-button size="small" link type="primary" @click="handleDownload(row.id)">下载</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </div>

      <!-- Single file share view -->
      <div v-else-if="shareInfo" class="file-info-container">
        <div class="file-header">
          <div class="file-icon">
            <el-icon :size="52" :color="getFileIconColor(shareInfo.fileType)"><component :is="getFileIcon(shareInfo.fileType)" /></el-icon>
          </div>
          <div class="file-details">
            <h2 class="file-name" :title="shareInfo.fileName">{{ shareInfo.fileName }}</h2>
            <div class="file-meta">
              <span>{{ formatSize(shareInfo.fileSize) }}</span>
              <span class="dot">&middot;</span>
              <span v-if="shareInfo.canPreview">支持在线预览</span>
              <span v-else>暂不支持在线预览</span>
            </div>
          </div>
        </div>

        <div v-if="shareInfo.canPreview" class="preview-box">
          <img v-if="shareInfo.previewType === 'image'" :src="shareInfo.fileUrl" alt="preview" class="preview-image" />
          <video v-else-if="shareInfo.previewType === 'video'" :src="shareInfo.fileUrl" controls class="preview-media" />
          <audio v-else-if="shareInfo.previewType === 'audio'" :src="shareInfo.fileUrl" controls class="preview-audio" />
          <iframe v-else-if="shareInfo.previewType === 'pdf'" :src="shareInfo.fileUrl" class="preview-frame" frameborder="0" />
          <iframe v-else-if="shareInfo.previewType === 'office'" :src="shareInfo.officePreviewUrl" class="preview-frame" frameborder="0" />
          <iframe v-else-if="shareInfo.previewType === 'text'" :src="shareInfo.fileUrl" class="preview-frame" frameborder="0" />
          <div v-else-if="shareInfo.previewType === 'markdown'" class="preview-markdown" v-loading="markdownLoading">
            <p v-if="previewError" role="alert">{{ previewError }}</p>
            <div v-else v-html="markdownHtml"></div>
          </div>
        </div>

        <div class="actions">
          <el-button type="primary" size="large" @click="handleDownload('')" :loading="downloading" class="download-btn">
            <el-icon class="el-icon--left"><Download /></el-icon>下载文件
          </el-button>
        </div>
      </div>
    </div>

    <!-- Folder item preview dialog -->
    <el-dialog v-model="itemPreviewVisible" :title="itemPreview?.fileName || '预览'" width="860px" destroy-on-close>
      <div v-if="itemPreview" class="preview-box" style="margin-bottom: 0">
        <img v-if="itemPreview.previewType === 'image'" :src="itemPreview.fileUrl" alt="preview" class="preview-image" />
        <video v-else-if="itemPreview.previewType === 'video'" :src="itemPreview.fileUrl" controls class="preview-media" />
        <audio v-else-if="itemPreview.previewType === 'audio'" :src="itemPreview.fileUrl" controls class="preview-audio" />
        <iframe v-else-if="itemPreview.previewType === 'pdf'" :src="itemPreview.fileUrl" class="preview-frame" frameborder="0" />
        <iframe v-else-if="itemPreview.previewType === 'office'" :src="itemPreview.officePreviewUrl" class="preview-frame" frameborder="0" />
        <iframe v-else-if="itemPreview.previewType === 'text'" :src="itemPreview.fileUrl" class="preview-frame" frameborder="0" />
        <div v-else-if="itemPreview.previewType === 'markdown'" class="preview-markdown" v-loading="itemMarkdownLoading">
          <div v-html="itemMarkdownHtml"></div>
        </div>
      </div>
      <template #footer>
        <el-button @click="itemPreviewVisible = false">关闭</el-button>
        <el-button v-if="itemPreview" type="primary" @click="handleDownload(itemPreview.fileId)">下载</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { accessShare, downloadSharedFile, listSharedFolder, previewSharedFile } from '@/api/share'
import { ElMessage } from 'element-plus'
import { Loading, CircleCloseFilled, Lock, Download, Document, Picture, VideoCamera, Headset, Files, Folder } from '@element-plus/icons-vue'
import { formatSize } from '@/utils/format'
import { renderMarkdown } from '@/utils/markdown'

const route = useRoute()
const raw = route.params.token || ''
const token = raw.match(/[a-fA-F0-9-]{20,}/)?.[0] || raw

const loading = ref(true)
const error = ref('')
const needCode = ref(false)
const shareInfo = ref(null)
const extractCode = ref('')
const verifying = ref(false)
const downloading = ref(false)
const markdownHtml = ref('')
const markdownLoading = ref(false)
const previewError = ref('')

// Folder share state
const folderLoading = ref(false)
const folderItems = ref([])
const folderTotal = ref(0)
const breadcrumbs = ref([])

// Item preview dialog state
const itemPreviewVisible = ref(false)
const itemPreview = ref(null)
const itemMarkdownHtml = ref('')
const itemMarkdownLoading = ref(false)

watch(shareInfo, async (info, _, onCleanup) => {
  markdownHtml.value = ''; previewError.value = ''; markdownLoading.value = false
  if (!info || info.needCode || info.isDir || !info.canPreview || info.previewType !== 'markdown') return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  markdownLoading.value = true
  try {
    const response = await fetch(info.fileUrl, { signal: controller.signal })
    if (!response.ok) throw new Error('预览加载失败')
    const source = await response.text()
    if (!controller.signal.aborted) markdownHtml.value = renderMarkdown(source)
  } catch (err) {
    if (!controller.signal.aborted) previewError.value = '预览加载失败，请刷新页面或下载文件查看'
  } finally {
    if (!controller.signal.aborted) markdownLoading.value = false
  }
})

function applyShareData(data) {
  shareInfo.value = data
  needCode.value = !!data.needCode
  if (data.isDir && !data.needCode) {
    folderItems.value = data.items || []
    folderTotal.value = data.total ?? folderItems.value.length
    breadcrumbs.value = data.folderId ? [{ id: data.folderId, name: data.fileName }] : []
  }
}

onMounted(() => {
  if (!token) { error.value = '无效的分享链接'; loading.value = false; return }
  loadShareInfo()
})

const loadShareInfo = async () => {
  loading.value = true; error.value = ''
  try {
    const data = await accessShare(token, '')
    applyShareData(data)
  } catch (err) {
    const msg = err.message || '获取分享信息失败'
    if (msg.includes('过期')) error.value = '分享链接已过期'
    else if (msg.includes('不存在') || msg.includes('失效')) error.value = '分享链接不存在或已失效'
    else error.value = msg
  } finally { loading.value = false }
}

const verifyCode = async () => {
  if (!extractCode.value) { ElMessage.warning('请输入提取码'); return }
  verifying.value = true
  try {
    const data = await accessShare(token, extractCode.value)
    applyShareData(data)
  }
  catch (err) { ElMessage.error(err.message || '提取码错误') }
  finally { verifying.value = false }
}

const openFolder = async (folderId) => {
  folderLoading.value = true
  try {
    const listing = await listSharedFolder(token, extractCode.value, folderId)
    folderItems.value = listing.items || []
    folderTotal.value = listing.total ?? folderItems.value.length
    breadcrumbs.value = listing.breadcrumbs || []
  } catch (err) {
    ElMessage.error(err.message || '加载目录失败')
  } finally {
    folderLoading.value = false
  }
}

const handlePreviewItem = async (row) => {
  try {
    const data = await previewSharedFile(token, extractCode.value, row.id)
    itemPreview.value = data
    itemMarkdownHtml.value = ''
    itemPreviewVisible.value = true
    if (data.previewType === 'markdown' && data.fileUrl) {
      itemMarkdownLoading.value = true
      try {
        const res = await fetch(data.fileUrl)
        if (res.ok) itemMarkdownHtml.value = renderMarkdown(await res.text())
      } finally {
        itemMarkdownLoading.value = false
      }
    }
  } catch (err) {
    ElMessage.error(err.message || '预览失败')
  }
}

const handleDownload = async (fileId = '') => {
  downloading.value = true
  try {
    const url = await downloadSharedFile(token, extractCode.value, fileId)
    window.location.assign(url)
  }
  catch (err) { ElMessage.error('下载失败：' + (err.message || '未知错误')) }
  finally { downloading.value = false }
}

const getFileIcon = (type) => ({ folder: Folder, image: Picture, video: VideoCamera, audio: Headset, document: Document }[type] || Files)
const getFileIconColor = (type) => ({ folder: '#F59E0B', image: '#EC4899', video: '#EF4444', audio: '#8B5CF6', document: '#2F6BFF' }[type] || '#6B7280')
</script>

<style scoped>
.share-link-page {
  min-height: 100vh;
  display: flex; justify-content: center; align-items: center;
  background: var(--cb-bg);
  padding: 20px;
}
.share-card {
  width: 100%; max-width: 920px;
  background: var(--cb-surface);
  border-radius: var(--cb-radius-lg);
  border: 1px solid var(--cb-border);
  box-shadow: var(--cb-shadow-md);
  padding: 32px;
}

.state-container { display: flex; flex-direction: column; align-items: center; gap: 12px; text-align: center; }
.state-container h3 { font-size: 20px; font-weight: 700; color: var(--cb-text); margin: 0; }
.state-container > p { color: var(--cb-text-secondary); font-size: 14px; margin: 0; }

.state-icon { width: 72px; height: 72px; border-radius: 50%; display: flex; align-items: center; justify-content: center; margin-bottom: 4px; }
.state-icon-error { background: var(--cb-danger-light); }
.state-icon-lock { background: var(--cb-warning-light); }

.error-text { color: var(--cb-danger); font-size: 14px; }
.hint-text { color: var(--cb-text-muted); margin-bottom: 4px; }
.code-input-wrapper { width: 100%; max-width: 320px; }

.file-info-container { text-align: center; }
.folder-share-container { text-align: left; }
.file-header { display: flex; align-items: center; gap: 16px; margin-bottom: 20px; text-align: left; }
.file-icon { flex-shrink: 0; }
.file-details { min-width: 0; }
.file-name { font-size: 20px; font-weight: 700; color: var(--cb-text); margin: 0 0 8px; word-break: break-all; }
.file-meta { color: var(--cb-text-secondary); font-size: 14px; }
.dot { margin: 0 8px; color: var(--cb-text-muted); }

.breadcrumb-bar {
  display: flex; flex-wrap: wrap; align-items: center; gap: 6px;
  padding: 10px 14px; margin-bottom: 12px;
  border: 1px solid var(--cb-border); border-radius: var(--cb-radius);
  background: var(--cb-bg-alt); font-size: 13px;
}
.crumb-item { color: var(--cb-primary); cursor: pointer; font-weight: 500; }
.crumb-item.active { color: var(--cb-text); cursor: default; font-weight: 600; }
.crumb-sep { color: var(--cb-text-muted); }

.folder-table-wrap { border: 1px solid var(--cb-border); border-radius: var(--cb-radius); overflow: hidden; }
.entry-name { cursor: pointer; color: var(--cb-text); }
.entry-name.is-folder { font-weight: 600; }
.entry-name:hover { color: var(--cb-primary); }

.preview-box {
  border: 1px solid var(--cb-border); border-radius: var(--cb-radius); overflow: hidden;
  margin-bottom: 24px; background: var(--cb-bg);
}
.preview-image { width: 100%; max-height: 520px; object-fit: contain; display: block; }
.preview-media { width: 100%; max-height: 520px; background: #000; }
.preview-audio { width: 100%; margin: 20px; }
.preview-frame { width: 100%; height: 520px; border: 0; }
.preview-markdown { min-height: 100px; max-height: 520px; overflow: auto; padding: 24px; text-align: left; line-height: 1.7; overflow-wrap: anywhere; }
.actions { display: flex; justify-content: center; }
.download-btn { min-width: 180px; }
</style>
