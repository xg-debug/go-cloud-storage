<template>
  <div class="topbar">
    <!-- Left: sidebar toggle + logo area handled by sidebar -->
    <div class="tb-left">
      <button class="tb-icon-btn" @click="$emit('toggle-sidebar')" title="折叠侧边栏">
        <el-icon :size="20"><Menu /></el-icon>
      </button>
    </div>

    <!-- Center: search -->
    <div class="tb-search">
      <div class="tb-search-box">
        <el-icon :size="15" class="tb-search-icon"><Search /></el-icon>
        <input
          v-model="query"
          class="tb-search-input"
          :placeholder="searchMode === 'ai' ? '按意思搜文件内容（TXT / MD / PDF / DOCX）' : '搜索云盘内文件'"
          @keyup.enter="doSearch"
          @focus="showHistory = true"
          @blur="hideHistoryDelay"
        />
        <button v-if="query" class="tb-search-clear" title="清空" @click="query = ''">
          <el-icon :size="14"><Close /></el-icon>
        </button>
        <div class="tb-search-modes" role="group" aria-label="搜索模式">
          <button
            type="button"
            class="tb-mode-btn"
            :class="{ active: searchMode === 'file' }"
            @mousedown.prevent
            @click="switchHeaderSearchMode('file')"
          >文件名</button>
          <button
            type="button"
            class="tb-mode-btn"
            :class="{ active: searchMode === 'ai' }"
            @mousedown.prevent
            @click="switchHeaderSearchMode('ai')"
          >AI 内容</button>
        </div>
        <kbd class="tb-search-kbd">⌘K</kbd>
      </div>
      <!-- Search history dropdown -->
      <div v-if="showHistory && searchHistory.length > 0" class="tb-search-dropdown">
        <div class="tb-sd-head">
          <span>最近搜索</span>
          <button @click="clearHistory">清除</button>
        </div>
        <div
          v-for="(h, idx) in searchHistory" :key="idx"
          class="tb-sd-item"
          @mousedown.prevent="selectHistory(h)"
        >
          <el-icon :size="14"><Clock /></el-icon>
          <span>{{ h }}</span>
        </div>
      </div>
    </div>

    <!-- Right: actions -->
    <div class="tb-right">
      <!-- Upload -->
      <button class="tb-icon-btn" @click="uploadDialogVisible = true" title="上传文件">
        <el-icon :size="20"><Upload /></el-icon>
      </button>

      <!-- Upload Queue -->
      <button
        class="tb-icon-btn"
        :class="{ 'has-badge': activeUploadCount > 0 }"
        @click="$emit('toggle-upload-queue')"
        title="上传队列"
      >
        <el-icon :size="20"><List /></el-icon>
        <span v-if="activeUploadCount > 0" class="tb-badge">{{ activeUploadCount }}</span>
      </button>
      <FileUploadDialog v-model="uploadDialogVisible" :parent-id="currentDirId" @success="onUploadDone" />

      <!-- Dark mode toggle -->
      <button class="tb-icon-btn" @click="toggleTheme" :title="isDark ? '切换亮色模式' : '切换深色模式'">
        <el-icon :size="20"><component :is="isDark ? Sunny : Moon" /></el-icon>
      </button>

      <!-- Notifications -->
      <el-dropdown trigger="click" placement="bottom-end" popper-class="hd-notif-popper">
        <button class="tb-icon-btn" :class="{ 'has-unread': unreadCount > 0 }">
          <el-icon :size="20"><Bell /></el-icon>
          <span v-if="unreadCount > 0" class="tb-badge">{{ unreadCount > 99 ? '99+' : unreadCount }}</span>
        </button>
        <template #dropdown>
          <div class="hd-notif">
            <div class="hd-notif-head">
              <strong>通知</strong>
              <el-button v-if="unreadCount" type="primary" link size="small" @click="markAllRead">全部已读</el-button>
            </div>
            <div v-if="!notifications.length" class="hd-notif-empty">
              <el-icon :size="32"><Bell /></el-icon>
              <span>暂无通知</span>
            </div>
            <div v-else class="hd-notif-list">
              <div v-for="n in notifications" :key="n.id" class="hd-notif-item" :class="{ unread: !n.is_read }" @click="readOne(n)">
                <span class="hd-notif-dot" v-if="!n.is_read"></span>
                <div>
                  <div class="hd-notif-title">{{ n.title }}</div>
                  <div class="hd-notif-msg">{{ n.message }}</div>
                  <div class="hd-notif-time">{{ n.created_at }}</div>
                </div>
              </div>
            </div>
          </div>
        </template>
      </el-dropdown>

      <!-- User -->
      <el-dropdown ref="userDropdownRef" trigger="click" placement="bottom-end" popper-class="hd-user-popper">
        <button class="tb-user-btn">
          <el-avatar :size="32" :src="user?.avatar">
            <el-icon :size="16"><User /></el-icon>
          </el-avatar>
        </button>
        <template #dropdown>
          <div class="hd-user-panel">
            <div class="hd-user-info">
              <el-avatar :size="44" :src="user?.avatar"><el-icon :size="20"><User /></el-icon></el-avatar>
              <div>
                <strong>{{ user?.username }}</strong>
                <span>{{ user?.email }}</span>
              </div>
            </div>
            <div class="hd-user-links">
              <button @click="goProfile">
                <el-icon :size="16"><User /></el-icon>个人中心
              </button>
              <button class="danger" @click="handleLogout">
                <el-icon :size="16"><SwitchButton /></el-icon>退出登录
              </button>
            </div>
          </div>
        </template>
      </el-dropdown>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useStore } from 'vuex'
import { ElMessage } from 'element-plus'
import {
  Bell, Clock, Close, List, Menu, Moon, Search, Sunny, SwitchButton, Upload, User
} from '@element-plus/icons-vue'
import { logout } from '@/api/auth'
import { getNotifications, markAsRead, markAllAsRead } from '@/api/notification'
import { getSearchHistory, deleteSearchHistory } from '@/api/file'
import FileUploadDialog from '@/components/FileUploadDialog.vue'
import { buildApiUrl } from '@/config/runtime'

const emit = defineEmits(['toggle-sidebar', 'toggle-upload-queue'])

const activeUploadCount = computed(() => {
  return (store.state.upload?.tasks || []).filter(t =>
    t.status === 'uploading' || t.status === 'pending' || t.status === 'paused'
  ).length
})

const route = useRoute()
const router = useRouter()
const store = useStore()
const user = computed(() => store.state.userInfo)
const currentDirId = computed(() => store.state.file.currentParentId || store.state.userInfo?.rootFolderId || '')

const query = ref('')
const searchMode = ref(route.query.mode === 'ai' ? 'ai' : 'file')
const userDropdownRef = ref(null)
const uploadDialogVisible = ref(false)
const notifications = ref([])
const unreadCount = ref(0)
const isDark = ref(localStorage.getItem('theme') === 'dark')
const searchHistory = ref([])
const showHistory = ref(false)
let hideTimer = null

function toggleTheme() {
  isDark.value = !isDark.value
  const theme = isDark.value ? 'dark' : 'light'
  localStorage.setItem('theme', theme)
  document.documentElement.setAttribute('data-theme', isDark.value ? 'dark' : 'light')
}

// 初始化主题
if (isDark.value) {
  document.documentElement.setAttribute('data-theme', 'dark')
}

function doSearch() {
  const kw = query.value.trim()
  if (kw) {
    const nextQuery = { search: kw }
    if (searchMode.value === 'ai') nextQuery.mode = 'ai'
    router.push({ name: 'MyDrive', query: nextQuery })
  }
}

function switchHeaderSearchMode(mode) {
  searchMode.value = mode
  if (query.value.trim()) doSearch()
}

watch(() => route.query.mode, mode => {
  searchMode.value = mode === 'ai' ? 'ai' : 'file'
})

async function loadSearchHistory() {
  try {
    const res = await getSearchHistory()
    searchHistory.value = res?.list || []
  } catch (e) { console.error('Failed to load search history', e) }
}

function hideHistoryDelay() {
  hideTimer = setTimeout(() => { showHistory.value = false }, 200)
}

function selectHistory(keyword) {
  query.value = keyword
  showHistory.value = false
  doSearch()
}

async function clearHistory() {
  try { await deleteSearchHistory(); searchHistory.value = [] } catch (e) { console.error('Failed to clear history', e) }
}

function onUploadDone() {
  store.commit('file/setNeedRefresh', true)
  store.commit('file/setNeedRefreshStorage', true)
}

async function loadNotifications() {
  try {
    const res = await getNotifications()
    notifications.value = res?.notifications || []
    unreadCount.value = res?.unread_count || notifications.value.filter(n => !n.is_read).length
  } catch (e) { console.error('Failed to load notifications', e) }
}

async function markAllRead() {
  try { await markAllAsRead(); notifications.value = []; unreadCount.value = 0 } catch (e) { console.error('Failed to mark all read', e) }
}

async function readOne(n) {
  try {
    await markAsRead(n.id)
    notifications.value = notifications.value.filter(x => x.id !== n.id)
    unreadCount.value = Math.max(0, unreadCount.value - 1)
  } catch (e) { console.error('Failed to mark as read', e) }
  if (n.link) router.push(n.link)
}

function goProfile() {
  userDropdownRef.value?.handleClose()
  router.push('/user')
}

async function handleLogout() {
  userDropdownRef.value?.handleClose()
  await store.dispatch('upload/cancelAll')
  try { await logout() } catch (e) { console.error('Logout failed', e) }
  store.commit('clearAuth')
  router.push('/login')
}

let sseSource = null
let sseReconnectTimer = null
let sseStopped = false

function startSSE() {
  if (sseStopped) return
  sseSource = new EventSource(buildApiUrl('/notification/stream'), { withCredentials: true })
  sseSource.addEventListener('notification', e => {
    try {
      const data = JSON.parse(e.data)
      if (data && data.title) {
        ElMessage({ message: data.title + ': ' + data.message, type: data.type || 'info' })
      }
      loadNotifications()
    } catch (e) { console.warn('SSE parse error', e) }
  })
  sseSource.onerror = () => {
    sseSource?.close()
    sseSource = null
    clearTimeout(sseReconnectTimer)
    if (!sseStopped) sseReconnectTimer = setTimeout(startSSE, 30000)
  }
}

function stopSSE() {
  sseStopped = true
  clearTimeout(sseReconnectTimer)
  sseReconnectTimer = null
  sseSource?.close()
  sseSource = null
}

onMounted(() => { sseStopped = false; loadNotifications(); loadSearchHistory(); startSSE() })
onUnmounted(() => { stopSSE(); clearTimeout(hideTimer) })
</script>

<style scoped>
.topbar {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 16px;
}

/* ── Left ── */
.tb-left { flex-shrink: 0; }

/* ── Search ── */
.tb-search {
  flex: 1;
  max-width: 580px;
  position: relative;
  margin: 0 auto;
}
.tb-search-box {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 40px;
  padding: 0 10px 0 12px;
  border: 1px solid var(--cb-border);
  border-radius: 10px;
  background: var(--cb-bg-alt);
  transition: all var(--cb-transition-fast);
}
.tb-search-box:focus-within {
  border-color: var(--cb-border-focus);
  background: var(--cb-surface);
}
.tb-search-icon {
  color: var(--cb-text-muted);
  pointer-events: none;
  flex-shrink: 0;
}
.tb-search-input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  font-size: 14px;
  color: var(--cb-text);
  outline: none;
}
.tb-search-input::placeholder { color: var(--cb-text-placeholder); font-weight: 500; }
.tb-search-clear {
  width: 20px; height: 20px;
  border: 0; border-radius: 50%;
  background: var(--cb-border);
  color: var(--cb-text-muted);
  cursor: pointer;
  display: flex; align-items: center; justify-content: center;
  flex-shrink: 0;
  transition: all var(--cb-transition-fast);
}
.tb-search-clear:hover { background: var(--cb-border-strong); color: var(--cb-text); }
.tb-search-modes {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 7px;
  background: var(--cb-bg);
  border: 1px solid var(--cb-border-light);
  flex-shrink: 0;
}
.tb-mode-btn {
  border: 0;
  border-radius: 5px;
  padding: 3px 8px;
  background: transparent;
  color: var(--cb-text-muted);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: all var(--cb-transition-fast);
}
.tb-mode-btn:hover { color: var(--cb-text); }
.tb-mode-btn.active {
  background: var(--cb-primary-light);
  color: var(--cb-primary);
}
.tb-search-kbd {
  padding: 2px 6px;
  border-radius: 4px;
  background: var(--cb-bg);
  border: 1px solid var(--cb-border);
  font-size: 11px;
  font-weight: 600;
  color: var(--cb-text-muted);
  font-family: inherit;
  pointer-events: none;
  flex-shrink: 0;
}

/* ── Buttons ── */
.tb-right {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}
.tb-icon-btn {
  width: 38px; height: 38px;
  border: 0;
  border-radius: 10px;
  background: transparent;
  color: var(--cb-text-secondary);
  cursor: pointer;
  display: flex; align-items: center; justify-content: center;
  position: relative;
  transition: all var(--cb-transition-fast);
}
.tb-icon-btn:hover { background: var(--cb-bg-alt); color: var(--cb-text); }
.tb-badge {
  position: absolute;
  top: 4px; right: 4px;
  min-width: 16px; height: 16px;
  padding: 0 4px;
  border-radius: 99px;
  background: var(--cb-danger);
  color: #fff;
  font-size: 10px;
  font-weight: 700;
  display: flex; align-items: center; justify-content: center;
  border: 2px solid var(--cb-surface);
}

/* ── User ── */
.tb-user-btn {
  width: 38px; height: 38px;
  border: 0; border-radius: 50%;
  background: transparent;
  cursor: pointer;
  padding: 2px;
  display: flex; align-items: center; justify-content: center;
  margin-left: 6px;
}

@media (max-width: 768px) {
  .tb-search { max-width: 240px; }
  .tb-search-kbd { display: none; }
}

.tb-search-dropdown {
  position: absolute;
  top: 100%;
  left: 0;
  right: 0;
  margin-top: 4px;
  background: var(--cb-surface);
  border: 1px solid var(--cb-border);
  border-radius: var(--cb-radius);
  box-shadow: var(--cb-shadow-md);
  z-index: 100;
  overflow: hidden;
}
.tb-sd-head {
  display: flex; justify-content: space-between; align-items: center;
  padding: 10px 14px;
  border-bottom: 1px solid var(--cb-border-light);
  font-size: 12px; color: var(--cb-text-muted); font-weight: 600;
}
.tb-sd-head button {
  border: 0; background: transparent;
  color: var(--cb-primary); cursor: pointer; font-size: 12px;
}
.tb-sd-item {
  display: flex; align-items: center; gap: 10px;
  padding: 10px 14px;
  cursor: pointer;
  font-size: 13px; color: var(--cb-text-secondary);
  transition: background var(--cb-transition-fast);
}
.tb-sd-item:hover { background: var(--cb-bg-alt); }
.tb-sd-item .el-icon { color: var(--cb-text-muted); flex-shrink: 0; }
</style>

<style>
.hd-notif-popper {
  border-radius: var(--cb-radius) !important;
  border: 1px solid var(--cb-border) !important;
  box-shadow: var(--cb-shadow-md) !important;
  padding: 0 !important; min-width: 320px !important;
  margin-top: 6px !important; overflow: hidden;
}
.hd-notif-head {
  display: flex; justify-content: space-between; align-items: center;
  padding: 14px 16px; border-bottom: 1px solid var(--cb-border-light);
}
.hd-notif-head strong { font-size: 14px; color: var(--cb-text); }
.hd-notif-empty {
  display: flex; flex-direction: column; align-items: center; gap: 8px;
  padding: 40px 16px; color: var(--cb-text-muted); font-size: 13px;
}
.hd-notif-list { max-height: 320px; overflow-y: auto; }
.hd-notif-item {
  display: flex; gap: 10px; padding: 12px 16px; cursor: pointer;
  border-bottom: 1px solid var(--cb-border-light);
  transition: background var(--cb-transition-fast);
}
.hd-notif-item:hover { background: var(--cb-bg-alt); }
.hd-notif-item.unread { background: #FAFBFC; }
.hd-notif-dot { width: 8px; height: 8px; border-radius: 50%; background: var(--cb-primary); margin-top: 4px; flex-shrink: 0; }
.hd-notif-title { font-size: 13px; font-weight: 600; color: var(--cb-text); margin-bottom: 2px; }
.hd-notif-msg { font-size: 12px; color: var(--cb-text-secondary); line-height: 1.4; }
.hd-notif-time { font-size: 11px; color: var(--cb-text-muted); margin-top: 4px; }

.hd-user-popper {
  border-radius: var(--cb-radius) !important;
  border: 1px solid var(--cb-border) !important;
  box-shadow: var(--cb-shadow-md) !important;
  padding: 0 !important; min-width: 220px !important;
  margin-top: 6px !important; overflow: hidden;
}
.hd-user-info {
  display: flex; align-items: center; gap: 12px;
  padding: 16px; border-bottom: 1px solid var(--cb-border-light);
}
.hd-user-info strong { display: block; font-size: 14px; color: var(--cb-text); }
.hd-user-info span { font-size: 12px; color: var(--cb-text-muted); }
.hd-user-links { padding: 6px; }
.hd-user-links button {
  width: 100%; display: flex; align-items: center; gap: 10px;
  padding: 10px 12px; border: 0; border-radius: 8px;
  background: transparent; font-size: 13px; font-weight: 500; color: var(--cb-text-secondary);
  cursor: pointer; transition: all var(--cb-transition-fast);
}
.hd-user-links button:hover { background: var(--cb-bg-alt); color: var(--cb-text); }
.hd-user-links button.danger { color: var(--cb-danger); }
.hd-user-links button.danger:hover { background: var(--cb-danger-light); }
</style>
