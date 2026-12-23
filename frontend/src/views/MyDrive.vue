<template>
  <div class="drive">
    <header class="workspace-header">
      <div class="workspace-heading">
        <div class="workspace-title-row">
          <el-button v-show="pathIdStack.length > 1" :icon="ArrowLeft" circle size="small" title="返回上一级" @click="goBack" />
          <h1 v-if="!isInFolder">我的文件</h1>
          <el-breadcrumb v-else separator="/">
            <el-breadcrumb-item @click="goRoot"><el-icon :size="14"><HomeFilled /></el-icon> 我的文件</el-breadcrumb-item>
            <el-breadcrumb-item v-for="(name, idx) in currentPath" :key="idx" @click="goToBreadcrumb(idx)">
              {{ name }}
            </el-breadcrumb-item>
          </el-breadcrumb>
        </div>
        <p>{{ searchSummary }}</p>
      </div>
      <div class="workspace-primary-actions">
        <el-button :icon="FolderAdd" @click="handleNewFolder">新建文件夹</el-button>
        <el-button type="primary" :icon="Upload" @click="uploadDialogVisible = true">上传文件</el-button>
      </div>
    </header>

    <div v-if="!aiSearchActive" class="workspace-toolbar">
      <div class="workspace-toolbar-left">
        <strong>{{ isSearching ? '文件名搜索结果' : (isInFolder ? currentPath[currentPath.length - 1] : '全部文件') }}</strong>
        <span v-if="!isSearching && fileList.length > 0" class="drive-sort-inline">
          <el-radio-group v-model="sortBy" size="small" @change="loadFiles">
            <el-radio-button value="created_at">时间</el-radio-button>
            <el-radio-button value="name">名称</el-radio-button>
            <el-radio-button value="size">大小</el-radio-button>
          </el-radio-group>
          <el-button size="small" link :icon="sortOrder === 'asc' ? SortUp : SortDown" :title="sortOrder === 'asc' ? '升序' : '降序'" @click="toggleSortOrder" />
        </span>
      </div>
      <el-button class="view-toggle-btn" size="small" @click="viewMode = viewMode === 'grid' ? 'list' : 'grid'" :title="viewMode === 'grid' ? '切换列表视图' : '切换网格视图'">
        <el-icon :size="16"><component :is="viewMode === 'grid' ? List : Grid" /></el-icon>
      </el-button>
    </div>

    <FileUploadDialog v-model="uploadDialogVisible" :parent-id="currentParentId" @success="handleUploadSuccess" />

    <!-- Search banner -->
    <div v-if="isSearching" class="drive-search-banner" :class="{ 'is-ai': aiSearchActive }">
      <div class="drive-search-copy">
        <el-icon><Search /></el-icon>
        <span>{{ aiSearchActive ? 'AI 内容搜索' : '按文件名搜索' }}“{{ searchKeyword }}”</span>
        <span class="drive-search-count">{{ aiSearchActive ? `${aiResults.length} 个相关文档` : `${total} 个结果` }}</span>
        <span v-if="aiSearchActive" class="drive-search-scope">· 仅来自你的 TXT / MD / PDF / DOCX</span>
      </div>
      <div class="drive-search-actions">
        <el-button v-if="aiSearchActive" size="small" plain :loading="aiBackfilling" @click="handleBackfillMissing">同步历史文档索引</el-button>
        <el-button v-if="aiSearchActive && !aiSearchLoading" size="small" link type="primary" @click="performAISearch(searchKeyword)">重新搜索</el-button>
        <el-button v-if="!aiSearchActive" type="primary" plain size="small" :icon="Search" @click="switchSearchMode('ai')">使用 AI 搜内容</el-button>
        <el-button v-else plain size="small" @click="switchSearchMode('file')">切换文件名搜索</el-button>
        <el-button type="primary" link size="small" @click="exitSearch">清除搜索</el-button>
      </div>
    </div>

    <div class="drive-workspace">
      <!-- File area -->
      <div class="drive-files" v-loading="aiSearchActive ? aiSearchLoading : loading" :element-loading-text="aiSearchActive ? '正在理解搜索内容…' : '正在加载…'">
      <!-- AI semantic results -->
      <section v-if="aiSearchActive" class="ai-search-results" aria-live="polite">
        <div class="ai-filter-bar">
          <div class="ai-filter-group" role="group" aria-label="按格式筛选">
            <button
              v-for="opt in AI_TYPE_FILTER_OPTIONS"
              :key="opt.value"
              type="button"
              class="ai-filter-pill"
              :class="{ 'is-active': aiTypeFilter === opt.value }"
              @click="selectAITypeFilter(opt.value)"
            >{{ opt.label }}</button>
          </div>
          <div class="ai-filter-group" role="group" aria-label="按目录范围筛选">
            <button
              type="button"
              class="ai-filter-pill"
              :class="{ 'is-active': aiFolderScope === 'all' }"
              @click="selectAIFolderScope('all')"
            >全部目录</button>
            <button
              type="button"
              class="ai-filter-pill"
              :class="{ 'is-active': aiFolderScope === 'current' && isInFolder }"
              :disabled="!isInFolder"
              :title="isInFolder ? `仅搜索“${currentFolderLabel}”及其子目录` : '进入子文件夹后可限定当前目录'"
              @click="selectAIFolderScope('current')"
            >{{ isInFolder ? `当前文件夹 · ${currentFolderLabel}` : '当前文件夹' }}</button>
          </div>
        </div>

        <div v-if="aiSearchError" class="ai-search-error" role="alert">
          <el-icon :size="20"><Warning /></el-icon>
          <div><strong>暂时无法完成 AI 搜索</strong><p>{{ aiSearchError }}</p></div>
          <el-button size="small" @click="performAISearch(searchKeyword)">重试</el-button>
        </div>

        <div v-else-if="!aiSearchLoading && aiResults.length" class="ai-result-list">
          <article v-for="(result, index) in aiResults" :key="`${result.fileId}-${result.version}-${index}`" class="ai-result-card" @dblclick="openAIResult(result)">
            <div class="ai-result-icon"><el-icon :size="22" :color="getFileIconColor(result.fileName, false)"><component :is="getFileIcon(result.fileName, false)" /></el-icon></div>
            <div class="ai-result-content">
              <div class="ai-result-title-row">
                <strong :title="result.fileName">{{ result.fileName }}</strong>
                <span v-if="fileExtensionBadge(result.fileName)" class="ai-result-ext">{{ fileExtensionBadge(result.fileName) }}</span>
                <span class="ai-result-score" :class="scoreBadgeClass(result.score)">相关度 {{ formatAIScore(result.score) }}</span>
                <span v-if="result.page" class="ai-result-loc-pill">第 {{ result.page }} 页</span>
                <span v-if="result.heading" class="ai-result-loc-pill">{{ result.heading }}</span>
              </div>
              <p class="ai-result-snippet" v-html="buildHighlightedSnippet(result.text, searchKeyword, 180)"></p>

              <div v-if="aiCardSummaryOpen[result.fileId]" class="ai-card-summary" @click.stop>
                <div class="ai-card-summary-head">
                  <strong>AI 要点摘要</strong>
                  <el-button
                    v-if="aiSummaryCache[result.fileId]"
                    size="small"
                    link
                    type="primary"
                    :loading="!!aiSummaryLoadingMap[result.fileId]"
                    @click="generateAISummary(result.fileId, true)"
                  >重新生成</el-button>
                </div>
                <div v-if="aiSummaryLoadingMap[result.fileId]" class="details-ai-summary-state">正在提炼文档要点…</div>
                <div v-else-if="aiSummaryErrorMap[result.fileId]" class="details-ai-summary-error">
                  <p>{{ aiSummaryErrorMap[result.fileId] }}</p>
                  <el-button size="small" plain @click="generateAISummary(result.fileId, false)">重试</el-button>
                </div>
                <div v-else-if="aiSummaryCache[result.fileId]" class="details-ai-summary-body">
                  <p class="details-ai-overview">{{ aiSummaryCache[result.fileId].summary }}</p>
                  <ul v-if="aiSummaryCache[result.fileId].points?.length" class="details-ai-points">
                    <li v-for="(pt, pIdx) in aiSummaryCache[result.fileId].points" :key="pIdx">{{ pt }}</li>
                  </ul>
                  <div v-if="aiSummaryCache[result.fileId].tags?.length" class="ai-summary-tags">
                    <span class="ai-summary-meta-label">推荐标签</span>
                    <span v-for="(tag, tIdx) in aiSummaryCache[result.fileId].tags" :key="tIdx" class="ai-tag-pill">{{ tag }}</span>
                  </div>
                  <div v-if="aiSummaryCache[result.fileId].suggestedName" class="ai-rename-suggest">
                    <span class="ai-summary-meta-label">建议文件名</span>
                    <span class="ai-rename-name" :title="aiSummaryCache[result.fileId].suggestedName">{{ aiSummaryCache[result.fileId].suggestedName }}</span>
                    <span v-if="aiSummaryCache[result.fileId].suggestedName === result.fileName" class="ai-rename-adopted">已采纳</span>
                    <el-button
                      v-else
                      size="small"
                      type="primary"
                      plain
                      :loading="!!aiRenamingMap[result.fileId]"
                      @click="adoptSuggestedRename(result.fileId, aiSummaryCache[result.fileId].suggestedName)"
                    >采纳重命名</el-button>
                  </div>
                </div>
              </div>

              <div v-if="result.matches?.length > 1" class="ai-result-subwrap">
                <button
                  type="button"
                  class="ai-result-expand-link"
                  @click.stop="toggleResultExpanded(result.fileId)"
                >{{ expandedAIResults[result.fileId] ? '收起其余片段 ▴' : `展开其余 ${result.matches.length - 1} 处相关片段 ▾` }}</button>
                <div v-if="expandedAIResults[result.fileId]" class="ai-result-submatches">
                  <div v-for="(snippet, sIdx) in result.matches.slice(1)" :key="sIdx" class="ai-submatch-item">
                    <div class="ai-submatch-meta">
                      <span>相关度 {{ formatAIScore(snippet.score) }}</span>
                      <span v-if="snippet.page">第 {{ snippet.page }} 页</span>
                      <span v-if="snippet.heading">{{ snippet.heading }}</span>
                      <el-button size="small" link type="primary" @click.stop="openAIResult(result, snippet)">从此位置预览</el-button>
                    </div>
                    <p class="ai-submatch-text" v-html="buildHighlightedSnippet(snippet.text, searchKeyword, 150)"></p>
                  </div>
                </div>
              </div>
            </div>
            <div class="ai-result-actions">
              <el-button size="small" plain :loading="!!aiSummaryLoadingMap[result.fileId]" @click.stop="toggleCardSummary(result.fileId)">
                {{ aiCardSummaryOpen[result.fileId] ? '收起摘要' : 'AI 摘要' }}
              </el-button>
              <el-button type="primary" plain size="small" :icon="View" @click.stop="openAIResult(result)">预览</el-button>
            </div>
          </article>
        </div>

        <div v-else-if="!aiSearchLoading" class="ai-empty-wrap">
          <EmptyState :icon="Search" title="没有找到相关内容" description="请换一种说法，或确认 TXT/Markdown/PDF/DOCX 文件已完成 AI 索引；结果仅来自你的文件" />
          <div class="ai-empty-actions">
            <el-button v-if="hasActiveAIFilters" plain size="small" @click="resetAIFilters">重置筛选条件</el-button>
            <el-button plain size="small" :loading="aiBackfilling" @click="handleBackfillMissing">同步历史文档索引</el-button>
          </div>
        </div>
      </section>

      <!-- Grid -->
      <div v-else-if="viewMode === 'grid'" class="file-grid">
        <article
          v-for="item in fileList" :key="item.id"
          class="file-card"
          :class="{ selected: selectedIds.includes(item.id), 'drag-over': dragOverId === item.id && item.is_dir, 'dragging': dragId === item.id }"
          :draggable="!item.is_dir"
          @dblclick="handleOpen(item)"
          @click.exact="onCardClick($event, item)"
          @contextmenu.prevent="showCtxMenu($event, item)"
          @dragstart="onDragStart($event, item)"
          @dragover.prevent="item.is_dir && onDragOver($event, item)"
          @dragleave="onDragLeave(item)"
          @drop="item.is_dir && onDrop(item)"
        >
          <!-- Checkbox -->
          <div class="fc-check" :class="{ show: selectedIds.includes(item.id) || hoveredId === item.id }">
            <el-checkbox
              :model-value="selectedIds.includes(item.id)"
              @change="toggleSelect(item)"
              @click.stop
            />
          </div>
          <!-- More menu -->
          <div class="fc-menu" :class="{ show: hoveredId === item.id }">
            <el-dropdown trigger="click" @command="cmd => handleAction(item, cmd)" placement="bottom-end">
              <button class="fc-menu-btn" @click.stop>
                <el-icon :size="15"><MoreFilled /></el-icon>
              </button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="rename"><el-icon><Edit /></el-icon>重命名</el-dropdown-item>
                  <el-dropdown-item command="star"><el-icon><Star /></el-icon>收藏</el-dropdown-item>
                  <el-dropdown-item command="download" v-if="!item.is_dir"><el-icon><Download /></el-icon>下载</el-dropdown-item>
                  <el-dropdown-item command="preview" v-if="!item.is_dir"><el-icon><View /></el-icon>预览</el-dropdown-item>
                  <el-dropdown-item command="aiSummary" v-if="isFileAIEligible(item)"><el-icon><Search /></el-icon>AI 要点摘要</el-dropdown-item>
                  <el-dropdown-item command="share"><el-icon><Share /></el-icon>分享</el-dropdown-item>
                  <el-dropdown-item command="move"><el-icon><FolderOpened /></el-icon>移动</el-dropdown-item>
                  <el-dropdown-item divided command="delete"><el-icon><Delete /></el-icon>删除</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>

          <!-- Thumbnail -->
          <div class="fc-thumb" :class="{ folder: item.is_dir }">
            <template v-if="item.is_dir">
              <el-icon :size="40"><Folder /></el-icon>
            </template>
            <template v-else-if="item.thumbnail_url">
              <img :src="item.thumbnail_url" :alt="item.name" @error="item.thumbnail_url = ''" />
            </template>
            <template v-else>
              <el-icon :size="40" :color="getFileIconColor(item.name, false)">
                <component :is="getFileIcon(item.name, false)" />
              </el-icon>
            </template>
          </div>

          <!-- Info -->
          <div class="fc-info">
            <div class="fc-name" :title="item.name">{{ item.name }}</div>
            <div class="fc-meta" @mouseenter="hoveredId = item.id" @mouseleave="hoveredId = null">
              <span>{{ item.size_str || '-' }}</span>
              <span class="fc-dot">·</span>
              <span>{{ formatTime(item.updated_at || item.modified || item.created_at) }}</span>
            </div>
          </div>
        </article>
      </div>

      <!-- List -->
      <div v-else class="cb-table-wrap">
        <el-table :data="fileList" row-key="id" @row-click="onTableRowClick" @row-dblclick="handleOpen" @selection-change="onSelectionChange">
          <el-table-column type="selection" width="44" />
          <el-table-column width="48">
            <template #default="{ row }">
              <el-icon :size="22" :color="getFileIconColor(row.name, row.is_dir)">
                <component :is="getFileIcon(row.name, row.is_dir)" />
              </el-icon>
            </template>
          </el-table-column>
          <el-table-column label="名称" min-width="300" show-overflow-tooltip>
            <template #default="{ row }"><span class="file-link">{{ row.name }}</span></template>
          </el-table-column>
          <el-table-column label="大小" width="100">
            <template #default="{ row }">{{ row.size_str || '-' }}</template>
          </el-table-column>
          <el-table-column label="修改日期" width="170">
            <template #default="{ row }">{{ row.updated_at || row.created_at }}</template>
          </el-table-column>
          <el-table-column label="操作" width="260" fixed="right">
            <template #default="{ row }">
              <div class="action-row">
                <el-button size="small" link @click="handleRename(row)"><el-icon><Edit /></el-icon>重命名</el-button>
                <el-button size="small" link @click="handleAction(row, 'download')" v-if="!row.is_dir"><el-icon><Download /></el-icon>下载</el-button>
                <el-button size="small" link @click="handleAction(row, 'preview')" v-if="!row.is_dir"><el-icon><View /></el-icon>预览</el-button>
                <el-dropdown @command="cmd => handleAction(row, cmd)">
                  <el-button size="small" link>更多<el-icon style="margin-left:2px;"><ArrowDown /></el-icon></el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item v-if="isFileAIEligible(row)" command="aiSummary"><el-icon><Search /></el-icon>AI 要点摘要</el-dropdown-item>
                      <el-dropdown-item command="share"><el-icon><Share /></el-icon>分享</el-dropdown-item>
                      <el-dropdown-item command="star"><el-icon><Star /></el-icon>收藏</el-dropdown-item>
                      <el-dropdown-item command="move"><el-icon><FolderOpened /></el-icon>移动</el-dropdown-item>
                      <el-dropdown-item divided command="delete"><el-icon><Delete /></el-icon>删除</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <!-- Pagination -->
      <div v-if="!aiSearchActive && total > pageSize" class="drive-pagination">
        <el-pagination
          background layout="prev, pager, next, total"
          :total="total" :page-size="pageSize" v-model:current-page="currentPage"
          @current-change="loadFiles"
        />
      </div>

      <!-- Empty -->
      <EmptyState v-if="!aiSearchActive && !loading && fileList.length === 0" :icon="Folder" :title="isSearching ? '没有找到匹配文件' : '此文件夹为空'" :description="isSearching ? '试试其他关键词，或使用 AI 搜索文件内容' : '拖拽文件到此处或点击上传按钮'" />
      <section v-if="!aiSearchActive && !loading && fileList.length === 0 && isSearching && fallbackAIResults.length" class="ai-fallback-panel" aria-live="polite">
        <div class="ai-fallback-head">
          <div>
            <strong>文件名未找到，但 AI 在以下文件内容中找到了相关片段</strong>
            <p>点击即可预览源文件或进入完整 AI 内容搜索</p>
          </div>
          <el-button type="primary" plain size="small" @click="switchSearchMode('ai')">进入完整 AI 搜索</el-button>
        </div>
        <div class="ai-result-list">
          <article v-for="(result, index) in fallbackAIResults" :key="`fallback-${result.fileId}-${index}`" class="ai-result-card" @dblclick="openAIResult(result)">
            <div class="ai-result-icon"><el-icon :size="24" :color="getFileIconColor(result.fileName, false)"><component :is="getFileIcon(result.fileName, false)" /></el-icon></div>
            <div class="ai-result-content">
              <div class="ai-result-title-row">
                <strong :title="result.fileName">{{ result.fileName }}</strong>
                <span v-if="fileExtensionBadge(result.fileName)" class="ai-result-ext">{{ fileExtensionBadge(result.fileName) }}</span>
                <span class="ai-result-score" :class="scoreBadgeClass(result.score)">相关度 {{ formatAIScore(result.score) }}</span>
                <span v-if="result.page" class="ai-result-loc-pill">第 {{ result.page }} 页</span>
                <span v-if="result.heading" class="ai-result-loc-pill">{{ result.heading }}</span>
              </div>
              <p class="ai-result-snippet" v-html="buildHighlightedSnippet(result.text, searchKeyword, 180)"></p>
            </div>
            <div class="ai-result-actions">
              <el-button type="primary" plain size="small" :icon="View" @click.stop="openAIResult(result)">预览</el-button>
            </div>
          </article>
        </div>
      </section>
      </div>

      <aside v-if="selectedFile" class="file-details" aria-label="文件详情">
        <div class="details-head">
          <strong>详情</strong>
          <button type="button" title="关闭详情" @click="selectedIds = []"><el-icon><Close /></el-icon></button>
        </div>
        <div class="details-preview" :class="{ folder: selectedFile.is_dir }">
          <img v-if="!selectedFile.is_dir && selectedFile.thumbnail_url" :src="selectedFile.thumbnail_url" :alt="selectedFile.name" @error="selectedFile.thumbnail_url = ''" />
          <el-icon v-else :size="52" :color="getFileIconColor(selectedFile.name, selectedFile.is_dir)">
            <component :is="getFileIcon(selectedFile.name, selectedFile.is_dir)" />
          </el-icon>
        </div>
        <h2 :title="selectedFile.name">{{ selectedFile.name }}</h2>
        <div class="details-actions">
          <el-button v-if="!selectedFile.is_dir" type="primary" :icon="View" @click="handleAction(selectedFile, 'preview')">预览</el-button>
          <el-button v-if="!selectedFile.is_dir" :icon="Download" @click="handleAction(selectedFile, 'download')">下载</el-button>
          <el-button :icon="Share" @click="handleAction(selectedFile, 'share')">分享</el-button>
        </div>
        <section v-if="selectedFileAIEligible" class="details-ai" aria-live="polite">
          <div class="details-ai-head">
            <strong>AI 索引</strong>
            <span class="details-ai-status" :class="`is-${aiIndexStatus}`">{{ aiIndexStatusLabel }}</span>
          </div>
          <p>{{ aiIndexStatusDescription }}</p>
          <div v-if="aiIndexUpdatedAt" class="details-ai-time">更新于 {{ formatTime(aiIndexUpdatedAt) }}</div>
          <el-button
            v-if="aiIndexCanReindex"
            size="small"
            type="primary"
            plain
            :loading="aiIndexReindexing"
            @click="handleAIReindex"
          >{{ aiIndexStatus === 'ready' ? '重新建立索引' : '建立 AI 索引' }}</el-button>
          <el-button v-else-if="aiIndexStatus === 'unavailable'" size="small" plain @click="loadSelectedFileAIIndex(selectedFile.id)">重试查询</el-button>
        </section>
        <section v-if="selectedFileAIEligible && aiIndexStatus === 'ready'" class="details-ai-summary" aria-live="polite">
          <div class="details-ai-head">
            <strong>AI 要点摘要</strong>
            <el-button
              v-if="selectedFileSummary"
              size="small"
              link
              type="primary"
              :loading="!!aiSummaryLoadingMap[selectedFile.id]"
              @click="generateAISummary(selectedFile.id, true)"
            >重新生成</el-button>
          </div>
          <div v-if="aiSummaryLoadingMap[selectedFile.id]" class="details-ai-summary-state">正在提炼文档要点…</div>
          <div v-else-if="aiSummaryErrorMap[selectedFile.id]" class="details-ai-summary-error">
            <p>{{ aiSummaryErrorMap[selectedFile.id] }}</p>
            <el-button size="small" plain @click="generateAISummary(selectedFile.id, false)">重试</el-button>
          </div>
          <div v-else-if="selectedFileSummary" class="details-ai-summary-body">
            <p class="details-ai-overview">{{ selectedFileSummary.summary }}</p>
            <ul v-if="selectedFileSummary.points?.length" class="details-ai-points">
              <li v-for="(pt, pIdx) in selectedFileSummary.points" :key="pIdx">{{ pt }}</li>
            </ul>
            <div v-if="selectedFileSummary.tags?.length" class="ai-summary-tags">
              <span class="ai-summary-meta-label">推荐标签</span>
              <span v-for="(tag, tIdx) in selectedFileSummary.tags" :key="tIdx" class="ai-tag-pill">{{ tag }}</span>
            </div>
            <div v-if="selectedFileSummary.suggestedName" class="ai-rename-suggest">
              <span class="ai-summary-meta-label">建议文件名</span>
              <span class="ai-rename-name" :title="selectedFileSummary.suggestedName">{{ selectedFileSummary.suggestedName }}</span>
              <span v-if="selectedFileSummary.suggestedName === selectedFile.name" class="ai-rename-adopted">已采纳</span>
              <el-button
                v-else
                size="small"
                type="primary"
                plain
                :loading="!!aiRenamingMap[selectedFile.id]"
                @click="adoptSuggestedRename(selectedFile.id, selectedFileSummary.suggestedName)"
              >采纳重命名</el-button>
            </div>
            <div v-if="selectedFileSummary.updatedAt" class="details-ai-time">
              {{ selectedFileSummary.model ? `${selectedFileSummary.model} · ` : '' }}{{ formatTime(selectedFileSummary.updatedAt) }}
            </div>
          </div>
          <div v-else class="details-ai-summary-empty">
            <p>按需提炼核心内容与 3–5 条要点。</p>
            <el-button size="small" type="primary" plain @click="generateAISummary(selectedFile.id, false)">生成 AI 摘要</el-button>
          </div>
        </section>
        <dl class="details-meta">
          <div><dt>类型</dt><dd>{{ selectedFile.is_dir ? '文件夹' : selectedFileType }}</dd></div>
          <div><dt>大小</dt><dd>{{ selectedFile.size_str || '-' }}</dd></div>
          <div><dt>修改时间</dt><dd>{{ formatTime(selectedFile.updated_at || selectedFile.modified || selectedFile.created_at) }}</dd></div>
          <div><dt>所在位置</dt><dd>{{ currentPath.length ? `我的文件 / ${currentPath.join(' / ')}` : '我的文件' }}</dd></div>
        </dl>
      </aside>
    </div>

    <!-- Batch actions bar -->
    <transition name="slide-up">
      <div v-if="selectedIds.length > 1" class="batch-bar">
        <span class="batch-count">已选择 {{ selectedIds.length }} 项</span>
        <div class="batch-actions">
          <el-button size="small" round @click="handleBatchAction('download')"><el-icon><Download /></el-icon>下载</el-button>
          <el-button size="small" round @click="handleBatchAction('move')"><el-icon><FolderOpened /></el-icon>移动</el-button>
          <el-button size="small" type="danger" round @click="handleBatchAction('delete')"><el-icon><Delete /></el-icon>删除</el-button>
        </div>
        <el-button size="small" link @click="selectedIds = []"><el-icon><Close /></el-icon></el-button>
      </div>
    </transition>

    <!-- Context menu -->
    <div
      v-if="ctxMenu.visible"
      class="ctx-menu"
      :style="{ top: ctxMenu.y + 'px', left: ctxMenu.x + 'px' }"
    >
      <button v-for="a in ctxActions" :key="a.cmd" @click="runCtxAction(a.cmd)" :class="{ danger: a.danger }">
        <el-icon :size="14"><component :is="a.icon" /></el-icon>{{ a.label }}
      </button>
    </div>

    <!-- Dialogs (same as before) -->
    <el-dialog v-model="renameDialogVisible" title="重命名" width="400px">
      <el-input v-model="renameForm.name" placeholder="输入新名称" @keyup.enter="confirmRename" />
      <template #footer>
        <el-button @click="renameDialogVisible = false">取消</el-button>
        <el-button type="primary" @click="confirmRename">确定</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="deleteDialogVisible" title="确认删除" width="420px">
      <div style="text-align:center;padding:16px 0;">
        <div style="width:56px;height:56px;border-radius:50%;background:#FEF2F2;display:inline-flex;align-items:center;justify-content:center;margin-bottom:16px;">
          <el-icon :size="28" color="#EF4444"><Warning /></el-icon>
        </div>
        <p style="font-size:15px;font-weight:600;color:var(--cb-text);">确定删除 <strong>{{ deleteTarget.name || deleteTarget.ids?.length + ' 个文件' }}</strong>？</p>
        <p style="font-size:13px;color:var(--cb-text-muted);margin-top:6px;">删除后可在回收站保留 7 天</p>
      </div>
      <template #footer>
        <el-button @click="deleteDialogVisible = false">取消</el-button>
        <el-button type="danger" @click="confirmDelete" :loading="deleting">确定删除</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="moveDialogVisible" title="移动到" width="480px">
      <p style="margin-bottom:14px;color:var(--cb-text-secondary);">将 <strong>{{ moveTarget.ids ? moveTarget.ids.length + ' 个文件' : moveTarget.name }}</strong> 移动到：</p>
      <div style="border:1px solid var(--cb-border);border-radius:8px;max-height:260px;overflow:auto;padding:8px;">
        <el-tree :data="folderTree" node-key="id" :props="{ label: 'name', children: 'children' }"
          highlight-current :expand-on-click-node="false" @node-click="onFolderSelect" />
      </div>
      <template #footer>
        <el-button @click="moveDialogVisible = false">取消</el-button>
        <el-button type="primary" @click="confirmMove" :loading="moving" :disabled="!selectedFolder">移动</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="newFolderVisible" title="新建文件夹" width="400px">
      <el-input v-model="newFolderName" placeholder="文件夹名称" maxlength="50" show-word-limit @keyup.enter="confirmNewFolder" />
      <template #footer>
        <el-button @click="newFolderVisible = false">取消</el-button>
        <el-button type="primary" @click="confirmNewFolder" :loading="creatingFolder">确定</el-button>
      </template>
    </el-dialog>

    <CreateShareDialog v-model="shareDialogVisible" :file-info="shareFileInfo" />

    <!-- Shortcuts help -->
    <el-dialog v-model="shortcutsHelpVisible" title="键盘快捷键" width="440px">
      <div class="shortcuts-grid">
        <div class="sc-item"><kbd>?</kbd><span>显示快捷键帮助</span></div>
        <div class="sc-item"><kbd>Ctrl</kbd>+<kbd>U</kbd><span>上传文件</span></div>
        <div class="sc-item"><kbd>Ctrl</kbd>+<kbd>F</kbd><span>聚焦搜索框</span></div>
        <div class="sc-item"><kbd>Ctrl</kbd>+<kbd>A</kbd><span>全选文件</span></div>
        <div class="sc-item"><kbd>Delete</kbd><span>删除选中文件</span></div>
        <div class="sc-item"><kbd>F2</kbd><span>重命名选中文件</span></div>
        <div class="sc-item"><kbd>Enter</kbd><span>打开文件/文件夹</span></div>
        <div class="sc-item"><kbd>Esc</kbd><span>取消选择</span></div>
        <div class="sc-item"><kbd>←</kbd><span>返回上级目录</span></div>
      </div>
      <p style="font-size:12px;color:var(--cb-text-muted);margin-top:12px;">macOS 上使用 Cmd 代替 Ctrl</p>
      <template #footer>
        <el-button @click="shortcutsHelpVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="previewVisible" :title="previewTitle" width="900px" top="5vh" destroy-on-close @close="closePreviewDialog">
      <div v-loading="previewLoading" class="preview-body">
        <div v-if="!previewLoading && previewData && previewAIEligible" class="preview-summary-bar">
          <div class="preview-summary-bar-head">
            <el-button size="small" type="primary" plain :loading="!!aiSummaryLoadingMap[previewData.id]" @click="togglePreviewSummary">
              {{ previewSummaryOpen ? '收起 AI 要点摘要' : 'AI 要点摘要' }}
            </el-button>
            <el-button
              v-if="previewSummaryOpen && previewSummary"
              size="small"
              link
              type="primary"
              :loading="!!aiSummaryLoadingMap[previewData.id]"
              @click="generateAISummary(previewData.id, true)"
            >重新生成</el-button>
          </div>
          <div v-if="previewSummaryOpen" class="preview-summary-card">
            <div v-if="aiSummaryLoadingMap[previewData.id]" class="details-ai-summary-state">正在提炼文档要点…</div>
            <div v-else-if="aiSummaryErrorMap[previewData.id]" class="details-ai-summary-error">
              <p>{{ aiSummaryErrorMap[previewData.id] }}</p>
              <el-button size="small" plain @click="generateAISummary(previewData.id, false)">重试</el-button>
            </div>
            <div v-else-if="previewSummary" class="details-ai-summary-body">
              <p class="details-ai-overview">{{ previewSummary.summary }}</p>
              <ul v-if="previewSummary.points?.length" class="details-ai-points">
                <li v-for="(pt, pIdx) in previewSummary.points" :key="pIdx">{{ pt }}</li>
              </ul>
              <div v-if="previewSummary.tags?.length" class="ai-summary-tags">
                <span class="ai-summary-meta-label">推荐标签</span>
                <span v-for="(tag, tIdx) in previewSummary.tags" :key="tIdx" class="ai-tag-pill">{{ tag }}</span>
              </div>
              <div v-if="previewSummary.suggestedName" class="ai-rename-suggest">
                <span class="ai-summary-meta-label">建议文件名</span>
                <span class="ai-rename-name" :title="previewSummary.suggestedName">{{ previewSummary.suggestedName }}</span>
                <span v-if="previewSummary.suggestedName === previewData.name" class="ai-rename-adopted">已采纳</span>
                <el-button
                  v-else
                  size="small"
                  type="primary"
                  plain
                  :loading="!!aiRenamingMap[previewData.id]"
                  @click="adoptSuggestedRename(previewData.id, previewSummary.suggestedName)"
                >采纳重命名</el-button>
              </div>
            </div>
          </div>
        </div>
        <div v-if="previewMatch && !previewLoading && previewData" class="preview-match-banner">
          <div class="preview-match-meta">
            <strong>AI 命中定位</strong>
            <span v-if="previewMatch.heading">{{ previewMatch.heading }}</span>
            <span v-if="previewMatch.page">第 {{ previewMatch.page }} 页</span>
            <div v-if="previewHitCount > 0" class="preview-match-nav">
              <span>命中 {{ previewHitIndex + 1 }} / {{ previewHitCount }}</span>
              <el-button size="small" link :disabled="previewHitCount <= 1" @click="navigatePreviewHit(-1)">上一处</el-button>
              <el-button size="small" link :disabled="previewHitCount <= 1" @click="navigatePreviewHit(1)">下一处</el-button>
            </div>
          </div>
          <p class="preview-match-text">{{ previewMatch.text }}</p>
          <button type="button" class="preview-match-close" title="关闭定位提示" @click="previewMatch = null"><el-icon :size="14"><Close /></el-icon></button>
        </div>
        <template v-if="previewData">
          <div v-if="previewData.preview_type === 'image'" class="preview-img-wrap">
            <button v-if="imageNav.hasPrev" class="preview-nav preview-nav-prev" @click="navImage(-1)"><el-icon :size="28"><ArrowLeft /></el-icon></button>
            <img :src="previewData.file_url" class="preview-img" />
            <button v-if="imageNav.hasNext" class="preview-nav preview-nav-next" @click="navImage(1)"><el-icon :size="28"><ArrowRight /></el-icon></button>
          </div>
          <video v-else-if="previewData.preview_type === 'video'" :src="previewData.file_url" controls class="preview-video" />
          <audio v-else-if="previewData.preview_type === 'audio'" :src="previewData.file_url" controls class="preview-audio" />
          <PdfPreviewViewer
            v-else-if="previewData.preview_type === 'pdf'"
            ref="pdfViewerRef"
            :url="previewData.file_url"
            :fallback-url="pdfPreviewUrl"
            :initial-page="Number(previewMatch?.page || 1)"
            :highlight-query="previewMatch?.query || ''"
            :highlight-text="previewMatch?.text || ''"
            @hits-change="onPdfHitsChange"
          />
          <iframe v-else-if="previewData.preview_type === 'office'" :src="previewData.office_preview_url" class="preview-frame" />
          <div v-else-if="previewData.preview_type === 'text' && !textPreviewFallback" ref="textPreviewRef" class="preview-text" v-html="highlightedTextHtml"></div>
          <iframe v-else-if="previewData.preview_type === 'text'" :src="previewData.file_url" class="preview-frame" />
          <div v-else-if="previewData.preview_type === 'markdown'" ref="markdownPreviewRef" class="preview-markdown" v-html="markdownHtml"></div>
          <div v-else class="preview-unsupported">此文件类型暂不支持在线预览</div>
        </template>
      </div>
      <template #footer>
        <el-button @click="previewVisible = false">关闭</el-button>
        <el-button type="primary" @click="handleDownload(previewData)">下载</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, nextTick, onMounted, watch, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useStore } from 'vuex'
import { ElMessage } from 'element-plus'
import {
  ArrowDown, ArrowLeft, ArrowRight, Close, Delete, Download, Edit, Folder, FolderAdd, FolderOpened,
  Grid, HomeFilled, List, MoreFilled, Search, Share, SortDown, SortUp, Star, Upload, View, Warning
} from '@element-plus/icons-vue'
import { listFiles, createFolder, deleteFile, batchDeleteFiles, renameFile, previewFile, searchFiles, getFolderTree, moveFile, batchMoveFiles, createBatchDownload } from '@/api/file'
import { addFavorite } from '@/api/favorite'
import { getFileIcon, getFileIconColor } from '@/utils/fileIcon'
import CreateShareDialog from '@/components/CreateShareDialog.vue'
import FileUploadDialog from '@/components/FileUploadDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import PdfPreviewViewer from '@/components/PdfPreviewViewer.vue'
import { useFileActions } from '@/composables/useFileActions'
import { renderMarkdown } from '@/utils/markdown'
import { buildHighlightedPlainText, buildHighlightedSnippet, extractHighlightTokens, extractMatchProbes } from '@/utils/previewHighlight'
import { AI_SUPPORTED_EXTENSIONS, generateAIFileSummary, getAIIndexStatus, getAIFileSummary, reindexAIFile, reindexMissingAIFiles, semanticSearch } from '@/api/ai'

const { download: doDownload, getFileType, isImage, formatTime } = useFileActions()

const route = useRoute()
const router = useRouter()
const store = useStore()

// ── State ──
const viewMode = ref(localStorage.getItem('driveViewMode') || 'grid')
const fileList = ref([])
const total = ref(0)
const loading = ref(false)
const currentParentId = ref('')
const currentPath = ref([])
const pathIdStack = ref([])
const searchKeyword = ref('')
const isSearching = ref(false)
const aiSearchActive = ref(false)
const aiSearchLoading = ref(false)
const aiSearchError = ref('')
const aiResults = ref([])
const expandedAIResults = ref({})
const aiCardSummaryOpen = ref({})
const aiBackfilling = ref(false)
const fallbackAIResults = ref([])
const aiTypeFilter = ref('all')
const aiFolderScope = ref('all')
const AI_TYPE_FILTER_OPTIONS = [
  { value: 'all', label: '全部', extensions: [] },
  { value: 'pdf', label: 'PDF', extensions: ['pdf'] },
  { value: 'docx', label: 'Word', extensions: ['docx'] },
  { value: 'md', label: 'Markdown', extensions: ['md'] },
  { value: 'txt', label: 'TXT', extensions: ['txt'] }
]
const hoveredId = ref(null)
const selectedIds = ref([])
const sortBy = ref('created_at')
const sortOrder = ref('desc')
const currentPage = ref(1)
const pageSize = ref(60)
const dragId = ref(null)
const dragOverId = ref(null)
let searchTimer = null
let aiSearchRequestId = 0
let fallbackAIRequestId = 0
let aiIndexRequestId = 0
let aiIndexPollTimer = null

// ── Computed ──
const isInFolder = computed(() => pathIdStack.value.length > 1)
const currentFolderLabel = computed(() => (currentPath.value.length ? currentPath.value[currentPath.value.length - 1] : '当前文件夹'))
const hasActiveAIFilters = computed(() => aiTypeFilter.value !== 'all' || (aiFolderScope.value === 'current' && isInFolder.value))
const searchSummary = computed(() => {
  if (!isSearching.value) return `${total.value} 项内容`
  if (aiSearchActive.value) return `AI 正在按内容搜索“${searchKeyword.value}”`
  return `正在按文件名搜索“${searchKeyword.value}”`
})
const selectedFile = computed(() => {
  if (selectedIds.value.length !== 1) return null
  return fileList.value.find(file => file.id === selectedIds.value[0]) || null
})
const selectedFileType = computed(() => {
  if (!selectedFile.value) return '-'
  const extension = selectedFile.value.file_extension || selectedFile.value.name.split('.').pop()
  return {
    image: '图片', video: '视频', audio: '音频', document: '文档', other: '其他文件'
  }[getFileType(extension)]
})
function isFileAIEligible(file) {
  if (!file || file.is_dir) return false
  const extension = String(file.file_extension || file.extension || file.name?.split('.').pop() || '').toLowerCase()
  return AI_SUPPORTED_EXTENSIONS.includes(extension)
}
const selectedFileAIEligible = computed(() => isFileAIEligible(selectedFile.value))
const aiIndexStatus = ref('idle')
const aiIndexErrorCode = ref('')
const aiIndexUpdatedAt = ref('')
const aiIndexRetryable = ref(false)
const aiIndexReindexing = ref(false)
const aiSummaryCache = ref({})
const aiSummaryLoadingMap = ref({})
const aiSummaryErrorMap = ref({})
const aiRenamingMap = ref({})
const previewSummaryOpen = ref(false)
const selectedFileSummary = computed(() => {
  const id = selectedFile.value?.id
  return id ? aiSummaryCache.value[id] || null : null
})
const previewAIEligible = computed(() => {
  const data = previewData.value
  if (!data) return false
  const ext = String(data.extension || data.file_extension || data.name?.split('.').pop() || '').toLowerCase()
  return AI_SUPPORTED_EXTENSIONS.includes(ext)
})
const previewSummary = computed(() => {
  const id = previewData.value?.id
  return id ? aiSummaryCache.value[id] || null : null
})
const aiIndexStatusLabel = computed(() => ({
  idle: '等待查询', loading: '查询中', missing: '尚未建立', pending: '等待处理', parsing: '正在解析',
  indexing: '正在索引', ready: '已就绪', failed: '处理失败', unsupported: '暂不支持',
  deleting: '正在清理', deleted: '已删除', unavailable: '服务不可用'
}[aiIndexStatus.value] || '未知状态'))
const aiIndexStatusDescription = computed(() => {
  if (aiIndexStatus.value === 'failed') {
    const reasonMap = {
      empty_document: '文档未包含可提取的文本（如纯图片扫描件或空白文件），无法建立索引。',
      document_too_large: '文档体积或文本长度超出解析限制，无法建立索引。',
      invalid_document: '文档结构损坏或受密码保护，暂时无法解析。',
      parser_unavailable: '当前服务器缺少该格式的解析组件。'
    }
    if (reasonMap[aiIndexErrorCode.value]) return reasonMap[aiIndexErrorCode.value]
  }
  return ({
    idle: '选择文件后查询 AI 索引状态。', loading: '正在获取索引状态…', missing: '该文件尚未建立内容索引。',
    pending: '任务已进入队列，不影响文件的其他操作。', parsing: '正在提取文件文本。', indexing: '正在生成并保存内容向量。',
    ready: '可在 AI 内容搜索中检索此文件。', failed: aiIndexRetryable.value ? '索引失败，可以重新提交任务。' : '索引失败，请稍后重试。',
    unsupported: '当前文件格式暂不支持。', deleting: '正在清理该文件的旧索引。', deleted: '该文件的索引已清理。',
    unavailable: 'AI 服务暂时不可用，不影响文件浏览、下载和分享。'
  }[aiIndexStatus.value] || '索引状态未知。')
})
const aiIndexCanReindex = computed(() => (
  aiIndexStatus.value === 'missing' || aiIndexStatus.value === 'ready' ||
  (aiIndexStatus.value === 'failed' && aiIndexRetryable.value)
))

// ── Context menu ──
const ctxMenu = ref({ visible: false, x: 0, y: 0, item: null })
const ctxActions = computed(() => {
  const item = ctxMenu.value.item
  const actions = [
    { cmd: 'rename', label: '重命名', icon: Edit },
    { cmd: 'star', label: '收藏', icon: Star },
    { cmd: 'download', label: '下载', icon: Download },
    { cmd: 'preview', label: '预览', icon: View },
  ]
  if (isFileAIEligible(item)) {
    actions.push({ cmd: 'aiSummary', label: 'AI 要点摘要', icon: Search })
  }
  actions.push(
    { cmd: 'share', label: '分享', icon: Share },
    { cmd: 'move', label: '移动', icon: FolderOpened },
    { cmd: 'delete', label: '删除', icon: Delete, danger: true },
  )
  return actions
})

function showCtxMenu(e, item) {
  ctxMenu.value = { visible: true, x: e.clientX, y: e.clientY, item }
}
function hideCtxMenu() { ctxMenu.value.visible = false }
function runCtxAction(cmd) {
  if (ctxMenu.value.item) handleAction(ctxMenu.value.item, cmd)
  hideCtxMenu()
}
function onDocumentClick() { hideCtxMenu() }

function onDragStart(e, item) {
  if (item.is_dir) return
  dragId.value = item.id
  e.dataTransfer.effectAllowed = 'move'
  e.dataTransfer.setData('text/plain', item.id)
}

function onDragOver(e, item) {
  if (!item.is_dir) return
  e.dataTransfer.dropEffect = 'move'
  dragOverId.value = item.id
}

function onDragLeave(item) {
  if (dragOverId.value === item.id) dragOverId.value = null
}

async function onDrop(folder) {
  dragOverId.value = null
  const fileId = dragId.value
  dragId.value = null
  if (!fileId || fileId === folder.id) return
  try {
    await moveFile({ fileId, targetFolderId: folder.id })
    ElMessage.success(`已移动到 ${folder.name}`)
    loadFiles()
  } catch { ElMessage.error('移动失败') }
}

function onKeydown(e) {
  // 忽略在 input/textarea 中的按键
  if (['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName)) return
  if (e.key === 'Delete' && selectedIds.value.length > 0) {
    e.preventDefault()
    handleBatchAction('delete')
  } else if (e.key === 'F2' && selectedIds.value.length === 1) {
    e.preventDefault()
    const item = fileList.value.find(f => f.id === selectedIds.value[0])
    if (item) handleRename(item)
  } else if ((e.ctrlKey || e.metaKey) && e.key === 'a') {
    e.preventDefault()
    selectedIds.value = fileList.value.map(f => f.id)
  } else if ((e.ctrlKey || e.metaKey) && e.key === 'u') {
    e.preventDefault()
    uploadDialogVisible.value = true
  } else if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
    e.preventDefault()
    document.querySelector('.tb-search-input')?.focus()
  } else if (e.key === 'Escape') {
    selectedIds.value = []
    hideCtxMenu()
  } else if (e.key === 'Enter' && selectedIds.value.length === 1) {
    const item = fileList.value.find(f => f.id === selectedIds.value[0])
    if (item) handleOpen(item)
  } else if (e.key === '?' && !e.ctrlKey && !e.metaKey) {
    e.preventDefault()
    shortcutsHelpVisible.value = true
  }
}

onMounted(() => document.addEventListener('click', onDocumentClick))
onMounted(() => document.addEventListener('keydown', onKeydown))
onUnmounted(() => document.removeEventListener('click', onDocumentClick))
onUnmounted(() => document.removeEventListener('keydown', onKeydown))
onUnmounted(() => clearTimeout(aiIndexPollTimer))

// ── Dialogs ──
const renameDialogVisible = ref(false)
const renameForm = ref({ id: '', name: '' })
const deleteDialogVisible = ref(false)
const deleteTarget = ref({})
const deleting = ref(false)
const moveDialogVisible = ref(false)
const moveTarget = ref({})
const folderTree = ref([])
const selectedFolder = ref(null)
const moving = ref(false)
const newFolderVisible = ref(false)
const newFolderName = ref('')
const creatingFolder = ref(false)
const shareDialogVisible = ref(false)
const shareFileInfo = ref({})
const uploadDialogVisible = ref(false)
const shortcutsHelpVisible = ref(false)
const previewVisible = ref(false)
const previewLoading = ref(false)
const previewData = ref(null)
const previewIndex = ref(-1)
const markdownHtml = ref('')
const previewMatch = ref(null)
const markdownPreviewRef = ref(null)
const textPreviewContent = ref('')
const textPreviewFallback = ref(false)
const textPreviewRef = ref(null)
const pdfViewerRef = ref(null)
const previewHitCount = ref(0)
const previewHitIndex = ref(0)
const highlightedTextResult = computed(() => {
  if (!textPreviewContent.value) return { html: '', hitCount: 0, initialHitIndex: 0 }
  return buildHighlightedPlainText(textPreviewContent.value, previewMatch.value?.query || '', previewMatch.value?.text || '')
})
const highlightedTextHtml = computed(() => highlightedTextResult.value.html)
const pdfPreviewUrl = computed(() => {
  const url = previewData.value?.file_url || ''
  if (!url) return ''
  const page = Number(previewMatch.value?.page || 0)
  if (page > 0 && !url.includes('#')) {
    return `${url}#page=${page}`
  }
  return url
})
const imageNav = computed(() => {
  const images = fileList.value.filter(f => !f.is_dir && isImage(f.name || f.extension || ''))
  const idx = previewIndex.value
  return {
    images,
    total: images.length,
    hasPrev: idx > 0,
    hasNext: idx < images.length - 1,
    current: idx + 1
  }
})
const previewTitle = computed(() => {
  if (!previewData.value) return '预览'
  const idx = imageNav.value.current
  const total = imageNav.value.total
  return total > 1 ? `${previewData.value.name} (${idx}/${total})` : previewData.value.name
})

// ── Load files ──
let listRequestId = 0
async function loadFiles() {
  const requestId = ++listRequestId
  ++fallbackAIRequestId
  fallbackAIResults.value = []
  loading.value = true
	try {
		const res = isSearching.value
      ? await searchFiles({ keyword: searchKeyword.value, page: currentPage.value, pageSize: pageSize.value })
      : await listFiles({ parentId: currentParentId.value, sortBy: sortBy.value, sortOrder: sortOrder.value, page: currentPage.value, pageSize: pageSize.value })
		if (requestId !== listRequestId) return
		fileList.value = res.list || []
		total.value = res.total || 0
		selectedIds.value = []
		if (isSearching.value && searchKeyword.value && !aiSearchActive.value && (res.total || 0) === 0 && fileList.value.length === 0) {
			loadFallbackAISearch(searchKeyword.value)
		}
  } catch { if (requestId === listRequestId) ElMessage.error('加载文件列表失败') }
  finally { if (requestId === listRequestId) loading.value = false }
}

async function loadFallbackAISearch(kw) {
  const query = String(kw || '').trim()
  if (!query) return
  const requestId = ++fallbackAIRequestId
  try {
    const res = await semanticSearch({ query, limit: 5 })
    if (requestId !== fallbackAIRequestId || aiSearchActive.value || !isSearching.value || fileList.value.length > 0) return
    fallbackAIResults.value = Array.isArray(res?.items) ? res.items : []
  } catch {
    if (requestId === fallbackAIRequestId) fallbackAIResults.value = []
  }
}

function findFolderPath(nodes, targetId, path = []) {
  for (const node of nodes || []) {
    const nextPath = [...path, node]
    if (node.id === targetId) return nextPath
    const found = findFolderPath(node.children, targetId, nextPath)
    if (found) return found
  }
  return null
}

async function resolveFolderPath(folder) {
  const rootId = store.state.userInfo?.rootFolderId || ''
  try {
    const res = await getFolderTree()
    const path = findFolderPath(res.list || [], folder.id)
    if (!path) return null
    const visiblePath = path.filter(node => node.id !== rootId)
    return {
      ids: [rootId, ...visiblePath.map(node => node.id)],
      names: visiblePath.map(node => node.name)
    }
  } catch {
    return null
  }
}

async function handleOpen(item) {
  if (item.is_dir) {
    const resolvedPath = isSearching.value ? await resolveFolderPath(item) : null
    searchKeyword.value = ''; isSearching.value = false
    currentParentId.value = item.id
    currentPath.value = resolvedPath ? resolvedPath.names : [...currentPath.value, item.name]
    pathIdStack.value = resolvedPath ? resolvedPath.ids : [...pathIdStack.value, item.id]
    currentPage.value = 1
    loadFiles()
  } else { handlePreview(item) }
}

function toggleSortOrder() {
  sortOrder.value = sortOrder.value === 'asc' ? 'desc' : 'asc'
  loadFiles()
}

function goRoot() {
  clearSearch(); currentPage.value = 1; currentParentId.value = store.state.userInfo?.rootFolderId || ''
  currentPath.value = []; pathIdStack.value = [currentParentId.value]; loadFiles()
}
function goToBreadcrumb(idx) {
  clearSearch(); currentPage.value = 1; currentPath.value = currentPath.value.slice(0, idx + 1)
  pathIdStack.value = pathIdStack.value.slice(0, idx + 2)
  currentParentId.value = pathIdStack.value[pathIdStack.value.length - 1]; loadFiles()
}
function goBack() {
  if (pathIdStack.value.length <= 1) return
  clearSearch(); currentPage.value = 1; pathIdStack.value.pop(); currentPath.value.pop()
  currentParentId.value = pathIdStack.value[pathIdStack.value.length - 1]; loadFiles()
}

// ── Select ──
function onCardClick(e, item) {
  if (e.ctrlKey || e.metaKey) toggleSelect(item)
	else if (e.shiftKey && selectedIds.value.length > 0) {
    const last = fileList.value.findIndex(f => f.id === selectedIds.value.at(-1))
    const cur = fileList.value.findIndex(f => f.id === item.id)
    const range = fileList.value.slice(Math.min(last, cur), Math.max(last, cur) + 1)
		selectedIds.value = [...new Set([...selectedIds.value, ...range.map(f => f.id)])]
	} else selectedIds.value = [item.id]
}
function toggleSelect(item) {
  const idx = selectedIds.value.indexOf(item.id)
  if (idx >= 0) selectedIds.value.splice(idx, 1)
  else selectedIds.value.push(item.id)
}
function onSelectionChange(sel) { selectedIds.value = sel.map(s => s.id) }
function onTableRowClick(row, column) {
  if (column?.type !== 'selection') selectedIds.value = [row.id]
}

// ── Actions ──
function handleAction(item, cmd) {
  const m = {
    rename: () => { renameForm.value = { id: item.id, name: item.name }; renameDialogVisible.value = true },
    download: () => handleDownload(item),
    preview: () => handlePreview(item),
    aiSummary: () => openFileAISummary(item),
    share: () => {
      const extension = item.file_extension || item.name.split('.').pop()
      shareFileInfo.value = {
        id: item.id,
        name: item.name,
        size: item.size,
        isDir: !!item.is_dir,
        fileType: item.is_dir ? 'folder' : getFileType(extension)
      }
      shareDialogVisible.value = true
    },
    star: () => { addFavorite(item.id).then(() => ElMessage.success('已收藏')).catch(() => ElMessage.error('收藏失败')) },
    move: () => handleMove(item),
    delete: () => { deleteTarget.value = item; deleteDialogVisible.value = true }
  }
  if (m[cmd]) m[cmd]()
}

function handleRename(row) { renameForm.value = { id: row.id, name: row.name }; renameDialogVisible.value = true }

async function confirmRename() {
  if (!renameForm.value.name.trim()) return
  try { await renameFile(renameForm.value.id, renameForm.value.name.trim()); ElMessage.success('已重命名'); renameDialogVisible.value = false; loadFiles() }
  catch { ElMessage.error('重命名失败') }
}


async function handlePreview(item, idx, options = {}) {
  if (!item || item.is_dir) return

  if (!options.preserveMatch) previewMatch.value = null
  previewSummaryOpen.value = false
  previewLoading.value = true; previewVisible.value = true; previewData.value = null; markdownHtml.value = ''
  textPreviewContent.value = ''; textPreviewFallback.value = false; previewHitCount.value = 0; previewHitIndex.value = 0

  // Track image index for carousel
  const images = fileList.value.filter(f => !f.is_dir && isImage(f.name || f.extension || ''))
  previewIndex.value = idx !== undefined ? idx : images.findIndex(f => f.id === item.id)

  try {
    const d = await previewFile(item.id); previewData.value = d
    if (!d.can_preview) ElMessage.warning('不支持在线预览')
    if (d.preview_type === 'text' && d.file_url) {
      if (Number(d.size || 0) <= 2 * 1024 * 1024) {
        try {
          const res = await fetch(d.file_url, { credentials: 'include' })
          if (!res.ok) throw new Error('预览加载失败')
          textPreviewContent.value = await res.text()
          await nextTick()
          syncTextPreviewHits()
        } catch {
          textPreviewFallback.value = true
        }
      } else {
        textPreviewFallback.value = true
      }
    } else if (d.preview_type === 'markdown' && d.file_url) {
      const res = await fetch(d.file_url)
      if (!res.ok) throw new Error('预览加载失败')
      const text = await res.text()
      markdownHtml.value = renderMarkdown(text)
      await nextTick()
      highlightMarkdownMatch()
    }
  } catch { previewVisible.value = false; ElMessage.error('预览失败') }
  finally { previewLoading.value = false }
}

function closePreviewDialog() {
  previewMatch.value = null
  previewSummaryOpen.value = false
  textPreviewContent.value = ''
  textPreviewFallback.value = false
  previewHitCount.value = 0
  previewHitIndex.value = 0
}

async function loadAISummary(fileId) {
  if (!fileId) return null
  try {
    const data = await getAIFileSummary(fileId)
    aiSummaryCache.value = { ...aiSummaryCache.value, [fileId]: data }
    aiSummaryErrorMap.value = { ...aiSummaryErrorMap.value, [fileId]: '' }
    return data
  } catch (error) {
    if (error?.message === '该文件尚未生成 AI 摘要') {
      aiSummaryCache.value = { ...aiSummaryCache.value, [fileId]: null }
    }
    return null
  }
}

async function generateAISummary(fileId, force = false) {
  if (!fileId || aiSummaryLoadingMap.value[fileId]) return
  aiSummaryLoadingMap.value = { ...aiSummaryLoadingMap.value, [fileId]: true }
  aiSummaryErrorMap.value = { ...aiSummaryErrorMap.value, [fileId]: '' }
  try {
    const data = await generateAIFileSummary(fileId, { force })
    aiSummaryCache.value = { ...aiSummaryCache.value, [fileId]: data }
  } catch (error) {
    aiSummaryErrorMap.value = {
      ...aiSummaryErrorMap.value,
      [fileId]: error?.message || 'AI 摘要生成失败，请稍后重试。'
    }
  } finally {
    aiSummaryLoadingMap.value = { ...aiSummaryLoadingMap.value, [fileId]: false }
  }
}

async function togglePreviewSummary() {
  const fileId = previewData.value?.id
  if (!fileId) return
  previewSummaryOpen.value = !previewSummaryOpen.value
  if (!previewSummaryOpen.value) return
  if (aiSummaryCache.value[fileId]) return
  const existing = await loadAISummary(fileId)
  if (!existing && previewSummaryOpen.value && previewData.value?.id === fileId) {
    await generateAISummary(fileId, false)
  }
}

async function adoptSuggestedRename(fileId, suggestedName) {
  const targetName = String(suggestedName || '').trim()
  if (!fileId || !targetName || aiRenamingMap.value[fileId]) return
  aiRenamingMap.value = { ...aiRenamingMap.value, [fileId]: true }
  try {
    await renameFile(fileId, targetName)
    fileList.value = fileList.value.map(item => (item.id === fileId ? { ...item, name: targetName } : item))
    aiResults.value = aiResults.value.map(item => (item.fileId === fileId ? { ...item, fileName: targetName } : item))
    fallbackAIResults.value = fallbackAIResults.value.map(item => (item.fileId === fileId ? { ...item, fileName: targetName } : item))
    if (previewData.value?.id === fileId) {
      previewData.value = { ...previewData.value, name: targetName }
    }
    if (previewMatch.value && previewData.value?.id === fileId) {
      previewMatch.value = { ...previewMatch.value, fileName: targetName }
    }
    ElMessage.success(`已采纳建议，重命名为「${targetName}」`)
    if (!aiSearchActive.value) {
      await loadFiles()
    }
  } catch (error) {
    ElMessage.error(error?.message || '重命名失败')
  } finally {
    const nextMap = { ...aiRenamingMap.value }
    delete nextMap[fileId]
    aiRenamingMap.value = nextMap
  }
}

function unwrapPreviewMarks(container) {
  if (!container) return
  container.querySelectorAll('mark.ai-preview-mark').forEach(mark => {
    const parent = mark.parentNode
    if (!parent) return
    parent.replaceChild(document.createTextNode(mark.textContent || ''), mark)
    parent.normalize()
  })
}

function wrapTextNodesWithMarks(container, tokens) {
  if (!container || !tokens.length || typeof document === 'undefined' || typeof NodeFilter === 'undefined') return []
  const lowered = tokens.map(t => String(t || '').toLowerCase()).filter(Boolean)
  if (!lowered.length) return []

  const walker = document.createTreeWalker(container, NodeFilter.SHOW_TEXT)
  const textNodes = []
  let node
  while ((node = walker.nextNode())) {
    const tag = node.parentElement?.tagName
    if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'MARK') continue
    if (node.nodeValue && node.nodeValue.trim()) textNodes.push(node)
  }

  const marks = []
  for (const textNode of textNodes) {
    const source = textNode.nodeValue || ''
    const lowerSource = source.toLowerCase()
    const ranges = []
    for (const tok of lowered) {
      let pos = 0
      while (pos < lowerSource.length) {
        const found = lowerSource.indexOf(tok, pos)
        if (found < 0) break
        ranges.push([found, found + tok.length])
        pos = found + tok.length
      }
    }
    if (!ranges.length) continue
    ranges.sort((a, b) => a[0] - b[0] || b[1] - a[1])
    const merged = []
    for (const [s, e] of ranges) {
      if (!merged.length || s > merged[merged.length - 1][1]) {
        merged.push([s, e])
      } else if (e > merged[merged.length - 1][1]) {
        merged[merged.length - 1][1] = e
      }
    }
    const frag = document.createDocumentFragment()
    let cursor = 0
    for (const [s, e] of merged) {
      if (s > cursor) frag.appendChild(document.createTextNode(source.slice(cursor, s)))
      const mark = document.createElement('mark')
      mark.className = 'ai-preview-mark'
      mark.textContent = source.slice(s, e)
      frag.appendChild(mark)
      marks.push(mark)
      cursor = e
    }
    if (cursor < source.length) frag.appendChild(document.createTextNode(source.slice(cursor)))
    textNode.parentNode?.replaceChild(frag, textNode)
  }
  return marks
}

function getPreviewHitElements(container) {
  if (!container) return []
  const marks = Array.from(container.querySelectorAll('mark.ai-preview-mark'))
  if (marks.length) return marks
  return Array.from(container.querySelectorAll('.ai-preview-highlight'))
}

function focusPreviewHit(container, hits, idx) {
  if (!container || !hits.length) {
    previewHitCount.value = 0
    previewHitIndex.value = 0
    return
  }
  const safeIdx = ((idx % hits.length) + hits.length) % hits.length
  hits.forEach((el, i) => el.classList.toggle('is-active', i === safeIdx))
  previewHitCount.value = hits.length
  previewHitIndex.value = safeIdx
  hits[safeIdx].scrollIntoView({ behavior: 'smooth', block: 'center' })
}

function syncTextPreviewHits() {
  const container = textPreviewRef.value
  const res = highlightedTextResult.value
  if (!container || !res.hitCount) {
    previewHitCount.value = 0
    previewHitIndex.value = 0
    return
  }
  const hits = Array.from(container.querySelectorAll('mark.ai-preview-mark'))
  focusPreviewHit(container, hits, res.initialHitIndex || 0)
}

function onPdfHitsChange({ total, current }) {
  previewHitCount.value = Number(total || 0)
  previewHitIndex.value = Number(current || 0)
}

function navigatePreviewHit(delta) {
  if (previewData.value?.preview_type === 'pdf') {
    if (delta > 0) pdfViewerRef.value?.nextHit()
    else pdfViewerRef.value?.prevHit()
    return
  }
  const container = previewData.value?.preview_type === 'text' ? textPreviewRef.value : markdownPreviewRef.value
  const hits = getPreviewHitElements(container)
  if (!hits.length) return
  focusPreviewHit(container, hits, previewHitIndex.value + delta)
}

function highlightMarkdownMatch() {
  const container = markdownPreviewRef.value
  const match = previewMatch.value
  if (!container || !match) {
    previewHitCount.value = 0
    previewHitIndex.value = 0
    return
  }
  unwrapPreviewMarks(container)
  container.querySelectorAll('.ai-preview-highlight').forEach(el => el.classList.remove('ai-preview-highlight'))

  const normalize = value => String(value || '').replace(/\s+/g, ' ').trim().toLowerCase()
  const headingNeedle = normalize(match.heading)
  let target = null
  if (headingNeedle) {
    const headings = Array.from(container.querySelectorAll('h1, h2, h3, h4, h5, h6'))
    target = headings.find(el => {
      const text = normalize(el.textContent)
      return text === headingNeedle || text.includes(headingNeedle)
    }) || null
  }
  if (!target && match.text) {
    const probe = normalize(match.text).slice(0, 24)
    if (probe.length >= 4) {
      const blocks = Array.from(container.querySelectorAll('p, li, blockquote, pre, td, h1, h2, h3, h4, h5, h6'))
      target = blocks.find(el => normalize(el.textContent).includes(probe)) || null
    }
  }
  if (target) {
    target.classList.add('ai-preview-highlight')
  }

  let marks = wrapTextNodesWithMarks(container, extractHighlightTokens(match.query || ''))
  if (!marks.length && match.text) {
    marks = wrapTextNodesWithMarks(container, extractMatchProbes(match.text))
    if (!marks.length) {
      marks = wrapTextNodesWithMarks(container, extractHighlightTokens(match.text))
    }
  }

  const hits = marks.length ? marks : (target ? [target] : [])
  if (!hits.length) {
    previewHitCount.value = 0
    previewHitIndex.value = 0
    return
  }
  let initialIdx = 0
  if (target && marks.length) {
    const insideIdx = marks.findIndex(mark => target.contains(mark))
    if (insideIdx >= 0) {
      initialIdx = insideIdx
    } else {
      const afterIdx = marks.findIndex(mark => Boolean(target.compareDocumentPosition(mark) & Node.DOCUMENT_POSITION_FOLLOWING))
      if (afterIdx >= 0) initialIdx = afterIdx
    }
  }
  focusPreviewHit(container, hits, initialIdx)
}

async function navImage(dir) {
  const images = imageNav.value.images
  const newIdx = previewIndex.value + dir
  if (newIdx < 0 || newIdx >= images.length) return
  const item = images[newIdx]
  await handlePreview(item, newIdx)
}

function handleDownload(item) { doDownload(item) }

async function confirmDelete() {
  deleting.value = true
  try {
    if (deleteTarget.value.ids) {
      const res = await batchDeleteFiles(deleteTarget.value.ids)
      const ok = res?.succeeded ?? 0
      const fail = res?.failed ?? 0
      if (fail > 0) ElMessage.warning(`已删除 ${ok} 项，失败 ${fail} 项`)
      else ElMessage.success(`已删除 ${ok} 项`)
      selectedIds.value = []
    } else {
      await deleteFile(deleteTarget.value.id)
      ElMessage.success('已移至回收站')
    }
    deleteDialogVisible.value = false; loadFiles()
  }
  catch { ElMessage.error('删除失败') }
  finally { deleting.value = false }
}

function markDisabledFolders(nodes, selfDisabledSet, subtreeDisabledSet = new Set(), parentDisabled = false) {
  return (nodes || []).map(node => {
    const inSubtree = parentDisabled || subtreeDisabledSet.has(node.id)
    const disabled = inSubtree || selfDisabledSet.has(node.id)
    return {
      ...node,
      disabled,
      children: markDisabledFolders(node.children, selfDisabledSet, subtreeDisabledSet, inSubtree)
    }
  })
}

async function handleMove(item) {
  moveTarget.value = item; moveDialogVisible.value = true; selectedFolder.value = null
  try {
    const res = await getFolderTree()
    const selfDisabledSet = new Set([item.parent_id || currentParentId.value])
    const subtreeDisabledSet = new Set(item.is_dir ? [item.id] : [])
    folderTree.value = markDisabledFolders(res.list || [], selfDisabledSet, subtreeDisabledSet)
  } catch { ElMessage.error('加载文件夹失败') }
}
function onFolderSelect(node) { if (!node.disabled) selectedFolder.value = node }
async function confirmMove() {
  if (!selectedFolder.value) return; moving.value = true
  try {
    if (moveTarget.value.ids) {
      const res = await batchMoveFiles(moveTarget.value.ids, selectedFolder.value.id)
      const ok = res?.succeeded ?? 0
      const fail = res?.failed ?? 0
      if (fail > 0) ElMessage.warning(`已移动 ${ok} 项，失败 ${fail} 项`)
      else ElMessage.success(`已移动 ${ok} 项`)
      selectedIds.value = []
    } else {
      await moveFile({ fileId: moveTarget.value.id, targetFolderId: selectedFolder.value.id })
      ElMessage.success('已移动')
    }
    moveDialogVisible.value = false; loadFiles()
  }
  catch { ElMessage.error('移动失败') }
  finally { moving.value = false }
}

function handleNewFolder() { newFolderName.value = ''; newFolderVisible.value = true }
async function confirmNewFolder() {
  if (!newFolderName.value.trim()) { ElMessage.warning('请输入名称'); return }
  creatingFolder.value = true
  try { await createFolder({ name: newFolderName.value.trim(), parentId: currentParentId.value }); ElMessage.success('已创建'); newFolderVisible.value = false; loadFiles() }
  catch { ElMessage.error('创建失败') }
  finally { creatingFolder.value = false }
}

async function handleBatchAction(cmd) {
  if (selectedIds.value.length === 0) return
  if (cmd === 'download') {
    await batchDownloadHandler()
  } else if (cmd === 'delete') {
    deleteTarget.value = { name: `${selectedIds.value.length} 项`, ids: selectedIds.value.slice() }
    deleteDialogVisible.value = true
  } else if (cmd === 'move') {
    batchMoveHandler()
  }
}

async function batchDownloadHandler() {
  const ids = selectedIds.value.filter(id => {
    const f = fileList.value.find(x => x.id === id)
    return f && !f.is_dir
  })
  if (ids.length === 0) {
    ElMessage.warning('请选择文件（不支持下载文件夹）')
    return
  }
  try {
    const task = await createBatchDownload(ids)
    if (!task?.downloadUrl) {
      throw new Error('missing download url')
    }
    const a = document.createElement('a')
    a.href = task.downloadUrl
    a.download = task.fileName || 'files.zip'
    a.rel = 'noopener'
    a.click()
    ElMessage.success('批量下载已开始')
  } catch {
    ElMessage.error('批量下载失败')
  }
}

function batchMoveHandler() {
  if (selectedIds.value.length === 0) return
  moveTarget.value = { name: `${selectedIds.value.length} 项`, ids: selectedIds.value.slice() }
  moveDialogVisible.value = true
  selectedFolder.value = null
  getFolderTree().then(res => {
    const selfDisabledSet = new Set([currentParentId.value])
    const subtreeDisabledSet = new Set(selectedIds.value)
    folderTree.value = markDisabledFolders(res.list || [], selfDisabledSet, subtreeDisabledSet)
  }).catch(() => ElMessage.error('加载文件夹失败'))
}

// ── Search ──
function onSearchInput() {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    const kw = searchKeyword.value.trim()
    if (!kw) { clearSearch(); loadFiles(); return }
    performSearch(kw)
  }, 300)
}
async function performSearch(kw) {
  ++aiSearchRequestId
  aiSearchActive.value = false
  aiSearchLoading.value = false
  aiSearchError.value = ''
  aiResults.value = []
  searchKeyword.value = String(kw).trim()
  isSearching.value = !!searchKeyword.value
  currentPage.value = 1
  await loadFiles()
}
async function performAISearch(kw) {
  const query = String(kw || '').trim()
  if (!query) return
  const requestId = ++aiSearchRequestId
  ++listRequestId
  ++fallbackAIRequestId
  searchKeyword.value = query
  isSearching.value = true
  aiSearchActive.value = true
  aiSearchLoading.value = true
  aiSearchError.value = ''
  aiResults.value = []
  expandedAIResults.value = {}
  aiCardSummaryOpen.value = {}
  fallbackAIResults.value = []
  selectedIds.value = []
  currentPage.value = 1
  const selectedType = AI_TYPE_FILTER_OPTIONS.find(opt => opt.value === aiTypeFilter.value)
  const extensions = selectedType ? selectedType.extensions : []
  const folderId = (aiFolderScope.value === 'current' && isInFolder.value) ? currentParentId.value : ''
  try {
    const res = await semanticSearch({ query, limit: 20, extensions, folderId })
    if (requestId !== aiSearchRequestId) return
    aiResults.value = Array.isArray(res?.items) ? res.items : []
  } catch (error) {
    if (requestId !== aiSearchRequestId) return
    aiSearchError.value = error?.message === 'AI 搜索暂时不可用'
      ? 'AI 服务尚未配置完成或正在启动，请稍后重试。文件名搜索仍可正常使用。'
      : (error?.message || '请稍后重试，或切换回文件名搜索。')
  } finally {
    if (requestId === aiSearchRequestId) aiSearchLoading.value = false
  }
}
function selectAITypeFilter(val) {
  if (aiTypeFilter.value === val) return
  aiTypeFilter.value = val
  if (aiSearchActive.value && searchKeyword.value) performAISearch(searchKeyword.value)
}
function selectAIFolderScope(val) {
  if (val === 'current' && !isInFolder.value) return
  if (aiFolderScope.value === val) return
  aiFolderScope.value = val
  if (aiSearchActive.value && searchKeyword.value) performAISearch(searchKeyword.value)
}
function resetAIFilters() {
  aiTypeFilter.value = 'all'
  aiFolderScope.value = 'all'
  if (aiSearchActive.value && searchKeyword.value) performAISearch(searchKeyword.value)
}
function toggleResultExpanded(fileId) {
  expandedAIResults.value = {
    ...expandedAIResults.value,
    [fileId]: !expandedAIResults.value[fileId]
  }
}
async function toggleCardSummary(fileId) {
  if (!fileId) return
  const next = !aiCardSummaryOpen.value[fileId]
  aiCardSummaryOpen.value = { ...aiCardSummaryOpen.value, [fileId]: next }
  if (!next || aiSummaryCache.value[fileId]) return
  const existing = await loadAISummary(fileId)
  if (!existing && aiCardSummaryOpen.value[fileId]) {
    await generateAISummary(fileId, false)
  }
}
async function openFileAISummary(item) {
  if (!item?.id || !isFileAIEligible(item)) return
  selectedIds.value = [item.id]
  await nextTick()
  if (aiSummaryCache.value[item.id]) return
  const existing = await loadAISummary(item.id)
  if (existing) return
  try {
    const status = await getAIIndexStatus(item.id)
    if (status?.status === 'ready') {
      await generateAISummary(item.id, false)
    } else {
      ElMessage.info('请等待或先为该文件建立 AI 索引后再生成摘要')
    }
  } catch {
    ElMessage.info('请先在右侧详情面板为该文件建立 AI 索引')
  }
}
function fileExtensionBadge(fileName) {
  const ext = String(fileName || '').split('.').pop().toUpperCase()
  return ['TXT', 'MD', 'MARKDOWN', 'PDF', 'DOCX'].includes(ext) ? (ext === 'MARKDOWN' ? 'MD' : ext) : ''
}
function scoreBadgeClass(score) {
  const value = Number(score)
  if (!Number.isFinite(value)) return 'is-low'
  if (value >= 0.72) return 'is-high'
  if (value >= 0.55) return 'is-medium'
  return 'is-low'
}
async function handleBackfillMissing() {
  if (aiBackfilling.value) return
  aiBackfilling.value = true
  try {
    const summary = await reindexMissingAIFiles()
    const queued = Number(summary?.queued || 0)
    const inProgress = Number(summary?.inProgress || 0)
    const alreadyReady = Number(summary?.alreadyReady || 0)
    if (queued > 0) {
      ElMessage.success(`已提交 ${queued} 个历史文档的 AI 索引任务，稍后可重新搜索`)
    } else if (inProgress > 0) {
      ElMessage.info(`已有 ${inProgress} 个文档正在建立索引`)
    } else if (alreadyReady > 0) {
      ElMessage.success('可索引的历史文档均已建立 AI 索引')
    } else {
      ElMessage.info('没有需要补充建立索引的历史文档')
    }
  } catch (error) {
    ElMessage.error(error?.message || '历史文档索引同步失败')
  } finally {
    aiBackfilling.value = false
  }
}
function switchSearchMode(mode) {
  const query = { ...route.query, search: searchKeyword.value }
  if (mode === 'ai') query.mode = 'ai'
  else delete query.mode
  router.replace({ name: 'MyDrive', query })
}
function exitSearch() {
  const query = { ...route.query }
  delete query.search
  delete query.mode
  router.replace({ name: 'MyDrive', query })
}
function clearSearch() {
  ++listRequestId
  ++aiSearchRequestId
  ++fallbackAIRequestId
  clearTimeout(searchTimer)
  searchKeyword.value = ''
  isSearching.value = false
  aiSearchActive.value = false
  aiSearchLoading.value = false
  aiSearchError.value = ''
  aiResults.value = []
  expandedAIResults.value = {}
  aiCardSummaryOpen.value = {}
  fallbackAIResults.value = []
  aiTypeFilter.value = 'all'
  aiFolderScope.value = 'all'
  currentPage.value = 1
}
function formatAIScore(score) {
  const value = Number(score)
  if (!Number.isFinite(value)) return '-'
  return `${Math.round(Math.max(0, Math.min(1, value)) * 100)}%`
}
function openAIResult(result, snippet = null) {
  if (!result?.fileId) return
  previewMatch.value = {
    fileName: result.fileName || '文件',
    query: searchKeyword.value || '',
    heading: snippet?.heading ?? result.heading ?? '',
    page: Number(snippet?.page ?? result.page ?? 0),
    text: snippet?.text ?? result.text ?? ''
  }
  handlePreview({ id: result.fileId, name: result.fileName || '文件', is_dir: false }, undefined, { preserveMatch: true })
}
function resetAIIndexState() {
  ++aiIndexRequestId
  clearTimeout(aiIndexPollTimer)
  aiIndexStatus.value = 'idle'
  aiIndexErrorCode.value = ''
  aiIndexUpdatedAt.value = ''
  aiIndexRetryable.value = false
  aiIndexReindexing.value = false
}
function scheduleAIIndexPoll(fileId, requestId) {
  clearTimeout(aiIndexPollTimer)
  if (!['pending', 'parsing', 'indexing'].includes(aiIndexStatus.value)) return
  aiIndexPollTimer = setTimeout(() => {
    if (requestId === aiIndexRequestId && selectedFile.value?.id === fileId) loadSelectedFileAIIndex(fileId, true)
  }, 2000)
}
async function loadSelectedFileAIIndex(fileId, polling = false) {
  if (!fileId || !selectedFileAIEligible.value) return
  const requestId = polling ? aiIndexRequestId : ++aiIndexRequestId
  clearTimeout(aiIndexPollTimer)
  if (!polling) aiIndexStatus.value = 'loading'
  try {
    const data = await getAIIndexStatus(fileId)
    if (requestId !== aiIndexRequestId || selectedFile.value?.id !== fileId) return
    aiIndexStatus.value = data?.status || 'missing'
    aiIndexErrorCode.value = data?.errorCode || ''
    aiIndexUpdatedAt.value = data?.updatedAt || ''
    aiIndexRetryable.value = !!data?.retryable
    if (aiIndexStatus.value === 'ready' && aiSummaryCache.value[fileId] === undefined) {
      loadAISummary(fileId)
    }
    scheduleAIIndexPoll(fileId, requestId)
  } catch (error) {
    if (requestId !== aiIndexRequestId || selectedFile.value?.id !== fileId) return
    aiIndexStatus.value = error?.message === '该文件尚未建立 AI 索引' ? 'missing' : 'unavailable'
    aiIndexErrorCode.value = ''
    aiIndexRetryable.value = aiIndexStatus.value === 'missing'
  }
}
async function handleAIReindex() {
  const fileId = selectedFile.value?.id
  if (!fileId || !selectedFileAIEligible.value) return
  const requestId = ++aiIndexRequestId
  clearTimeout(aiIndexPollTimer)
  aiIndexReindexing.value = true
  try {
    const data = await reindexAIFile(fileId)
    if (requestId !== aiIndexRequestId || selectedFile.value?.id !== fileId) return
    aiIndexStatus.value = data?.status || 'pending'
    aiIndexRetryable.value = false
    const nextCache = { ...aiSummaryCache.value }
    delete nextCache[fileId]
    aiSummaryCache.value = nextCache
    ElMessage.success('AI 索引任务已提交')
    scheduleAIIndexPoll(fileId, requestId)
  } catch (error) {
    if (requestId === aiIndexRequestId && selectedFile.value?.id === fileId) ElMessage.error(error?.message || 'AI 索引任务提交失败')
  } finally {
    if (requestId === aiIndexRequestId && selectedFile.value?.id === fileId) aiIndexReindexing.value = false
  }
}
function refreshCurrentView() {
  if (aiSearchActive.value) performAISearch(searchKeyword.value)
  else loadFiles()
}
function handleUploadSuccess() { refreshCurrentView(); store.commit('file/setNeedRefreshStorage', true) }

// ── Helpers ──

// ── Init ──
onMounted(() => {
  const rootId = store.state.userInfo?.rootFolderId || ''
  if (!rootId) { ElMessage.error('用户数据加载中，请刷新'); return }
  currentParentId.value = rootId; pathIdStack.value = [rootId]

  const sq = route.query.search
  if (sq) {
    searchKeyword.value = String(sq)
    if (route.query.mode === 'ai') performAISearch(sq)
    else performSearch(sq)
    return
  }
  const pid = route.query.parentId
  if (pid) { currentParentId.value = pid; pathIdStack.value = [pid] }
  loadFiles()
})

// 监听路由搜索参数变化（Header 搜索时已在本页面不会重新 mounted）
watch(() => [route.query.search, route.query.mode], ([kw, mode]) => {
  if (kw) {
    searchKeyword.value = String(kw)
    if (mode === 'ai') performAISearch(kw)
    else performSearch(kw)
  }
  else { clearSearch(); loadFiles() }
})

// 视图模式持久化
watch(viewMode, val => { localStorage.setItem('driveViewMode', val) })

// 同步当前文件夹到 store，Header 上传按钮使用
watch(currentParentId, val => { store.commit('file/setCurrentParentId', val) })

watch(isInFolder, inFolder => {
  if (!inFolder && aiFolderScope.value === 'current') {
    aiFolderScope.value = 'all'
  }
})

watch(() => store.state.file.needRefresh, val => {
  if (val) { refreshCurrentView(); store.commit('file/setNeedRefresh', false) }
})

watch(() => selectedFile.value?.id, fileId => {
  resetAIIndexState()
  if (fileId && selectedFileAIEligible.value) loadSelectedFileAIIndex(fileId)
})
</script>

<style scoped>
.drive {
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--cb-bg);
}

/* ── Desktop workspace header ── */
.workspace-header {
  min-height: 84px;
  padding: 18px 28px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  flex-shrink: 0;
  background: var(--cb-surface);
  border-bottom: 1px solid var(--cb-border-light);
}
.workspace-heading { min-width: 0; }
.workspace-title-row { display: flex; align-items: center; gap: 10px; min-height: 30px; }
.workspace-title-row h1 {
  margin: 0;
  color: var(--cb-text);
  font-size: 22px;
  font-weight: 800;
  letter-spacing: -.35px;
}
.workspace-heading p {
  margin: 4px 0 0;
  color: var(--cb-text-muted);
  font-size: 12px;
  font-weight: 600;
}
.workspace-primary-actions { display: flex; align-items: center; gap: 8px; flex-shrink: 0; }
.workspace-toolbar {
  min-height: 54px;
  padding: 10px 28px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  flex-shrink: 0;
  background: var(--cb-bg);
  border-bottom: 1px solid var(--cb-border-light);
}
.workspace-toolbar-left { display: flex; align-items: center; min-width: 0; }
.workspace-toolbar-left > strong { color: var(--cb-text); font-size: 14px; white-space: nowrap; }
.drive-sort-inline {
  display: inline-flex; align-items: center; gap: 4px;
  margin-left: 12px;
}
.drive-sort-inline .el-radio-group { --el-radio-button-bg-color: var(--cb-bg-alt); }
.view-toggle-btn {
  width: 32px; height: 32px;
  border: 1px solid var(--cb-border);
  border-radius: 8px;
  background: var(--cb-surface);
  display: flex; align-items: center; justify-content: center;
}

/* ── Search banner ── */
.drive-search-banner {
  display: flex; align-items: center; justify-content: space-between; gap: 16px;
  padding: 10px 28px;
  background: var(--cb-primary-light);
  font-size: 13px; color: var(--cb-primary); font-weight: 600;
  border-bottom: 1px solid var(--cb-primary-soft);
}
.drive-search-banner.is-ai {
  background: var(--cb-surface);
  border-bottom: 1px solid var(--cb-border-light);
  color: var(--cb-text);
}
.drive-search-copy, .drive-search-actions { display: flex; align-items: center; gap: 8px; }
.drive-search-copy { min-width: 0; }
.drive-search-copy > span:not(.drive-search-count):not(.drive-search-scope) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.drive-search-count { color: var(--cb-primary); font-weight: 600; white-space: nowrap; }
.drive-search-scope { color: var(--cb-text-muted); font-size: 12px; font-weight: 500; white-space: nowrap; }
.drive-search-actions { flex-shrink: 0; flex-wrap: wrap; }

/* ── AI semantic search ── */
.ai-search-results { width: 100%; }
.ai-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 14px;
}
.ai-filter-group {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.ai-filter-pill {
  padding: 5px 12px;
  border: 1px solid var(--cb-border);
  border-radius: 999px;
  background: var(--cb-surface);
  color: var(--cb-text-secondary);
  font-size: 12px;
  font-weight: 550;
  cursor: pointer;
  transition: all var(--cb-transition-fast);
}
.ai-filter-pill:hover:not(:disabled) {
  border-color: var(--cb-primary-soft);
  color: var(--cb-primary);
}
.ai-filter-pill.is-active {
  border-color: var(--cb-primary);
  background: var(--cb-primary-light);
  color: var(--cb-primary);
  font-weight: 650;
}
.ai-filter-pill:disabled {
  opacity: .5;
  cursor: not-allowed;
}
.ai-empty-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ai-search-error {
  display: flex; align-items: center; justify-content: flex-start; gap: 18px;
  margin-bottom: 14px; padding: 14px 16px;
  border: 1px solid var(--el-color-warning-light-5); border-radius: 10px;
  background: var(--el-color-warning-light-9); color: var(--el-color-warning);
}
.ai-search-error strong { color: var(--cb-text); font-size: 13px; }
.ai-search-error p { margin: 3px 0 0; color: var(--cb-text-muted); font-size: 12px; line-height: 1.5; }
.ai-search-error > div { flex: 1; }
.ai-empty-wrap { display: flex; flex-direction: column; align-items: center; gap: 10px; }
.ai-result-list { display: grid; gap: 10px; }
.ai-result-card {
  display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: start; gap: 14px;
  padding: 15px 18px; border: 1px solid var(--cb-border); border-radius: 12px;
  background: var(--cb-surface); cursor: default; transition: all var(--cb-transition-fast);
}
.ai-result-card:hover { border-color: var(--cb-border-strong); box-shadow: var(--cb-shadow-xs); transform: translateY(-1px); }
.ai-result-icon { width: 40px; height: 40px; display: grid; place-items: center; border-radius: 9px; background: var(--cb-bg-alt); }
.ai-result-content { min-width: 0; }
.ai-result-title-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.ai-result-title-row strong { overflow: hidden; color: var(--cb-text); font-size: 14px; text-overflow: ellipsis; white-space: nowrap; max-width: 440px; }
.ai-result-ext {
  padding: 1px 6px; border-radius: 4px; background: var(--cb-bg-alt);
  border: 1px solid var(--cb-border-light); color: var(--cb-text-muted); font-size: 10px; font-weight: 700;
}
.ai-result-score { flex-shrink: 0; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 650; }
.ai-result-score.is-high { background: var(--el-color-success-light-9); color: var(--el-color-success); }
.ai-result-score.is-medium { background: var(--cb-primary-light); color: var(--cb-primary); }
.ai-result-score.is-low { background: var(--cb-bg-alt); color: var(--cb-text-muted); }
.ai-result-loc-pill {
  padding: 1px 7px; border-radius: 999px; background: var(--cb-bg-alt);
  color: var(--cb-text-muted); font-size: 11px; font-weight: 500;
}
.ai-result-actions { display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
.ai-result-actions .el-button + .el-button { margin-left: 0; }
.ai-result-snippet {
  margin: 7px 0 0; color: var(--cb-text-secondary); font-size: 13px; line-height: 1.65;
  word-break: break-word;
  display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden;
}
.ai-result-snippet :deep(.ai-hl), .ai-submatch-text :deep(.ai-hl) {
  background: rgba(250, 204, 21, .32); color: inherit; padding: 0 2px; border-radius: 3px; font-weight: 600;
}
.ai-card-summary {
  margin-top: 10px; padding: 10px 12px; border: 1px solid var(--cb-border-light);
  border-radius: 9px; background: var(--cb-bg-alt);
}
.ai-card-summary-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.ai-card-summary-head strong { font-size: 12px; color: var(--cb-text); }
.ai-result-subwrap { margin-top: 8px; }
.ai-result-expand-link {
  border: 0; padding: 0; background: transparent; color: var(--cb-text-muted);
  font-size: 12px; font-weight: 500; cursor: pointer;
}
.ai-result-expand-link:hover { color: var(--cb-primary); }
.ai-result-submatches { margin-top: 8px; padding-top: 8px; border-top: 1px dashed var(--cb-border-light); display: grid; gap: 6px; }
.ai-submatch-item { padding: 8px 10px; border-radius: 8px; background: var(--cb-bg-alt); }
.ai-submatch-meta { display: flex; align-items: center; gap: 8px; font-size: 11px; color: var(--cb-text-muted); margin-bottom: 4px; }
.ai-submatch-text {
  margin: 0; font-size: 12px; color: var(--cb-text-secondary); line-height: 1.55; word-break: break-word;
  display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden;
}
.ai-fallback-panel { margin-top: 18px; padding: 16px; border: 1px solid var(--cb-border); border-radius: 12px; background: var(--cb-surface); }
.ai-fallback-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; margin-bottom: 12px; }
.ai-fallback-head strong { font-size: 13px; color: var(--cb-text); }
.ai-fallback-head p { margin: 3px 0 0; font-size: 12px; color: var(--cb-text-muted); }

/* ── Files ── */
.drive-workspace { flex: 1; min-height: 0; display: flex; overflow: hidden; }
.drive-files { flex: 1; min-width: 0; overflow: auto; padding: 20px 28px 32px; }

.file-details {
  width: clamp(280px, 24vw, 340px);
  flex-shrink: 0;
  padding: 18px 20px 28px;
  overflow-y: auto;
  background: var(--cb-surface);
  border-left: 1px solid var(--cb-border);
  box-shadow: -10px 0 24px rgba(15, 23, 42, .025);
}
.details-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 18px; }
.details-head strong { color: var(--cb-text); font-size: 14px; }
.details-head button {
  width: 30px; height: 30px; padding: 0; border: 0; border-radius: 7px;
  display: grid; place-items: center; background: transparent; color: var(--cb-text-muted); cursor: pointer;
}
.details-head button:hover { background: var(--cb-bg-alt); color: var(--cb-text); }
.details-preview {
  height: 180px;
  display: grid;
  place-items: center;
  overflow: hidden;
  background: var(--cb-bg-alt);
  border: 1px solid var(--cb-border-light);
  border-radius: var(--cb-radius);
}
.details-preview.folder { background: #fffbf0; }
.details-preview img { width: 100%; height: 100%; object-fit: contain; }
.file-details h2 {
  margin: 16px 0;
  overflow: hidden;
  color: var(--cb-text);
  font-size: 16px;
  font-weight: 750;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.details-actions { display: flex; flex-wrap: wrap; gap: 8px; padding-bottom: 20px; border-bottom: 1px solid var(--cb-border-light); }
.details-actions .el-button + .el-button { margin-left: 0; }
.details-ai { margin-top: 16px; padding: 13px 14px; border: 1px solid var(--cb-border-light); border-radius: 10px; background: var(--cb-bg-alt); }
.details-ai-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.details-ai-head strong { color: var(--cb-text); font-size: 13px; }
.details-ai-status { padding: 2px 7px; border-radius: 999px; background: var(--cb-bg); color: var(--cb-text-muted); font-size: 11px; font-weight: 650; }
.details-ai-status.is-ready { background: var(--el-color-success-light-9); color: var(--el-color-success); }
.details-ai-status.is-failed, .details-ai-status.is-unavailable { background: var(--el-color-danger-light-9); color: var(--el-color-danger); }
.details-ai-status.is-pending, .details-ai-status.is-parsing, .details-ai-status.is-indexing { background: var(--cb-primary-light); color: var(--cb-primary); }
.details-ai p { margin: 8px 0; color: var(--cb-text-secondary); font-size: 12px; line-height: 1.55; }
.details-ai-time { margin-bottom: 8px; color: var(--cb-text-muted); font-size: 11px; }
.details-ai-summary { margin-top: 12px; padding: 13px 14px; border: 1px solid var(--cb-border-light); border-radius: 10px; background: var(--cb-bg-alt); }
.details-ai-summary-state { margin-top: 8px; color: var(--cb-text-muted); font-size: 12px; }
.details-ai-summary-empty p, .details-ai-summary-error p { margin: 8px 0; color: var(--cb-text-secondary); font-size: 12px; line-height: 1.55; }
.details-ai-overview { margin: 8px 0 6px; color: var(--cb-text); font-size: 12.5px; font-weight: 500; line-height: 1.6; }
.details-ai-points { margin: 0 0 8px; padding-left: 16px; color: var(--cb-text-secondary); font-size: 12px; line-height: 1.6; }
.details-ai-points li + li { margin-top: 4px; }
.ai-summary-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}
.ai-summary-meta-label {
  color: var(--cb-text-muted);
  font-size: 11px;
  font-weight: 600;
  flex-shrink: 0;
}
.ai-tag-pill {
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--cb-primary-light);
  color: var(--cb-primary);
  font-size: 11px;
  font-weight: 600;
}
.ai-rename-suggest {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
  padding: 7px 10px;
  border: 1px dashed var(--cb-border);
  border-radius: 8px;
  background: var(--cb-surface);
}
.ai-rename-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--cb-text);
  font-size: 12px;
  font-weight: 600;
}
.ai-rename-adopted {
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--el-color-success-light-9);
  color: var(--el-color-success);
  font-size: 11px;
  font-weight: 600;
}
.preview-summary-bar { margin-bottom: 12px; }
.preview-summary-bar-head { display: flex; align-items: center; gap: 10px; }
.preview-summary-card { margin-top: 8px; padding: 12px 14px; border: 1px solid var(--cb-border-light); border-radius: 10px; background: var(--cb-bg-alt); }
.details-meta { margin: 18px 0 0; }
.details-meta > div { display: grid; grid-template-columns: 74px minmax(0, 1fr); gap: 12px; padding: 8px 0; }
.details-meta dt { color: var(--cb-text-muted); font-size: 12px; }
.details-meta dd { margin: 0; color: var(--cb-text-secondary); font-size: 12px; line-height: 1.5; word-break: break-word; }

.drive-pagination {
  display: flex;
  justify-content: center;
  padding: 8px 0 4px;
}

.file-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 12px;
}

/* ── File card ── */
.file-card {
  position: relative;
  border: 1px solid var(--cb-border);
  border-radius: var(--cb-radius);
  background: var(--cb-surface);
  cursor: pointer;
  transition: all var(--cb-transition-fast);
  overflow: hidden;
}
.file-card:hover {
  border-color: var(--cb-border-strong);
  transform: translateY(-2px);
  box-shadow: var(--cb-shadow);
}
.file-card.selected {
  border-color: var(--cb-primary);
  background: var(--cb-primary-light);
  box-shadow: 0 0 0 2px rgba(47,107,255,.12);
}
.file-card.dragging { opacity: 0.4; }
.file-card.drag-over {
  border-color: var(--cb-primary);
  background: var(--cb-primary-light);
  box-shadow: inset 0 0 0 2px var(--cb-primary);
  transform: scale(1.03);
}

/* Check & menu overlays */
.fc-check, .fc-menu {
  position: absolute; top: 8px; z-index: 3;
  opacity: 0; transition: opacity .15s;
}
.fc-check { left: 8px; }
.fc-menu { right: 8px; }
.fc-check.show, .fc-menu.show { opacity: 1; }
.fc-menu-btn {
  width: 28px; height: 28px;
  border: 0; border-radius: 6px;
  background: var(--cb-surface);
  color: var(--cb-text-secondary);
  cursor: pointer;
  display: flex; align-items: center; justify-content: center;
  box-shadow: var(--cb-shadow-xs);
  transition: all var(--cb-transition-fast);
}
.fc-menu-btn:hover { background: var(--cb-bg-alt); color: var(--cb-text); }

/* Thumb */
.fc-thumb {
  height: 124px;
  display: flex; align-items: center; justify-content: center;
  background: var(--cb-bg-alt);
  border-bottom: 1px solid var(--cb-border-light);
}
.fc-thumb.folder { background: #FFFBF0; }
.fc-thumb img { width: 100%; height: 100%; object-fit: cover; }
.fc-thumb .el-icon { transition: transform .2s var(--cb-ease); }
.file-card:hover .fc-thumb .el-icon { transform: scale(1.06); }

/* Info */
.fc-info { padding: 12px 14px; }
.fc-name {
  font-size: 13px; font-weight: 600; color: var(--cb-text);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  margin-bottom: 4px;
}
.fc-meta { display: flex; gap: 4px; font-size: 11px; color: var(--cb-text-muted); }
.fc-dot { font-weight: 700; }

/* ── Batch bar ── */
.batch-bar {
  position: fixed;
  bottom: 24px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 100;
  display: flex; align-items: center; gap: 12px;
  padding: 10px 16px;
  background: var(--cb-text);
  border-radius: 99px;
  box-shadow: var(--cb-shadow-xl);
}
.batch-count {
  font-size: 13px; font-weight: 600; color: #fff;
  white-space: nowrap;
}
.batch-actions { display: flex; gap: 6px; }
.batch-bar .el-button--small { background: rgba(255,255,255,.15); color: #fff; border: 0; }
.batch-bar .el-button--small:hover { background: rgba(255,255,255,.22); }
.batch-bar .el-button--danger { background: rgba(239,68,68,.4); }
.batch-bar .el-button--link { color: rgba(255,255,255,.6); }

.slide-up-enter-active, .slide-up-leave-active { transition: all .25s var(--cb-ease); }
.slide-up-enter-from, .slide-up-leave-to { opacity: 0; transform: translateX(-50%) translateY(12px); }

/* ── Context menu ── */
.ctx-menu {
  position: fixed;
  z-index: 2000;
  min-width: 180px;
  padding: 6px;
  background: var(--cb-surface);
  border: 1px solid var(--cb-border);
  border-radius: var(--cb-radius);
  box-shadow: var(--cb-shadow-lg);
}
.ctx-menu button {
  width: 100%;
  display: flex; align-items: center; gap: 10px;
  padding: 9px 12px;
  border: 0; border-radius: 6px;
  background: transparent;
  font-size: 13px; font-weight: 500; color: var(--cb-text-secondary);
  cursor: pointer;
  transition: all var(--cb-transition-fast);
}
.ctx-menu button:hover { background: var(--cb-bg-alt); color: var(--cb-text); }
.ctx-menu button.danger { color: var(--cb-danger); }
.ctx-menu button.danger:hover { background: var(--cb-danger-light); }

/* ── List ── */
.file-link { font-weight: 600; color: var(--cb-text); cursor: pointer; }
.file-link:hover { color: var(--cb-primary); }
.action-row { display: flex; align-items: center; }

/* ── Previews ── */
.preview-body { min-height: 280px; }
.preview-match-banner {
  position: relative;
  margin-bottom: 12px;
  padding: 10px 36px 10px 14px;
  border: 1px solid var(--cb-primary-soft);
  border-radius: 10px;
  background: var(--cb-primary-light);
}
.preview-match-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; font-size: 12px; color: var(--cb-primary); margin-bottom: 4px; }
.preview-match-meta strong { font-weight: 700; }
.preview-match-nav { display: inline-flex; align-items: center; gap: 6px; margin-left: auto; }
.preview-match-nav span { font-size: 11px; font-weight: 600; color: var(--cb-primary); }
.preview-match-text {
  margin: 0;
  font-size: 12px;
  color: var(--cb-text-secondary);
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.preview-match-close {
  position: absolute; top: 8px; right: 8px;
  width: 24px; height: 24px; border: 0; border-radius: 6px;
  background: transparent; color: var(--cb-text-muted); cursor: pointer;
  display: grid; place-items: center;
}
.preview-match-close:hover { background: rgba(47, 107, 255, .12); color: var(--cb-text); }
.preview-markdown :deep(.ai-preview-highlight) {
  background: rgba(250, 204, 21, .22);
  border-radius: 6px;
  padding: 2px 6px;
  outline: 2px solid rgba(234, 179, 8, .38);
}
.preview-text {
  max-height: 520px;
  overflow: auto;
  padding: 20px 24px;
  border: 1px solid var(--cb-border-light);
  border-radius: var(--cb-radius);
  background: var(--cb-surface);
  color: var(--cb-text);
  font-size: 13px;
  line-height: 1.7;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
  white-space: pre-wrap;
  word-break: break-word;
}
.preview-text :deep(mark.ai-preview-mark),
.preview-markdown :deep(mark.ai-preview-mark) {
  background: rgba(250, 204, 21, .38);
  color: inherit;
  padding: 0 2px;
  border-radius: 3px;
}
.preview-text :deep(mark.ai-preview-mark.is-active),
.preview-markdown :deep(mark.ai-preview-mark.is-active) {
  background: rgba(249, 115, 22, .38);
  outline: 2px solid rgba(234, 88, 12, .75);
}
.preview-img-wrap { position: relative; display: flex; align-items: center; justify-content: center; }
.preview-img { width: 100%; max-height: 520px; object-fit: contain; display: block; }
.preview-nav {
  position: absolute; top: 50%; transform: translateY(-50%);
  width: 44px; height: 44px;
  border: 0; border-radius: 50%;
  background: var(--cb-surface);
  color: var(--cb-text-secondary);
  cursor: pointer;
  display: flex; align-items: center; justify-content: center;
  box-shadow: var(--cb-shadow-md);
  transition: all var(--cb-transition-fast);
  z-index: 2;
}
.preview-nav:hover { background: var(--cb-bg-alt); color: var(--cb-text); box-shadow: var(--cb-shadow-lg); }
.preview-nav-prev { left: 8px; }
.preview-nav-next { right: 8px; }
.preview-video { width: 100%; max-height: 520px; background: #000; }
.preview-audio { width: 100%; margin: 16px 0; }
.preview-frame { width: 100%; height: 520px; border: 0; }
.preview-unsupported { text-align: center; padding: 60px 0; color: var(--cb-text-muted); }
.preview-markdown {
  max-height: 520px;
  overflow-y: auto;
  padding: 24px 32px;
  background: var(--cb-surface);
  border: 1px solid var(--cb-border-light);
  border-radius: var(--cb-radius);
  font-size: 14px;
  line-height: 1.8;
  color: var(--cb-text);
}
.preview-markdown :deep(h1) { font-size: 1.8em; font-weight: 700; margin: 0.8em 0 0.5em; border-bottom: 1px solid var(--cb-border-light); padding-bottom: 0.3em; }
.preview-markdown :deep(h2) { font-size: 1.5em; font-weight: 700; margin: 0.8em 0 0.4em; }
.preview-markdown :deep(h3) { font-size: 1.25em; font-weight: 600; margin: 0.7em 0 0.3em; }
.preview-markdown :deep(p) { margin: 0.5em 0; }
.preview-markdown :deep(code) {
  background: var(--cb-bg-alt);
  padding: 2px 6px;
  border-radius: 4px;
  font-size: 0.9em;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
}
.preview-markdown :deep(pre) {
  background: var(--cb-bg);
  border: 1px solid var(--cb-border-light);
  border-radius: 8px;
  padding: 16px;
  overflow-x: auto;
  margin: 0.8em 0;
}
.preview-markdown :deep(pre code) { background: transparent; padding: 0; }
.preview-markdown :deep(blockquote) {
  border-left: 4px solid var(--cb-primary);
  margin: 0.8em 0;
  padding: 4px 16px;
  color: var(--cb-text-secondary);
  background: var(--cb-bg-alt);
  border-radius: 0 8px 8px 0;
}
.preview-markdown :deep(table) { border-collapse: collapse; width: 100%; margin: 0.8em 0; }
.preview-markdown :deep(th), .preview-markdown :deep(td) { border: 1px solid var(--cb-border); padding: 8px 12px; text-align: left; }
.preview-markdown :deep(th) { background: var(--cb-bg-alt); font-weight: 600; }
.preview-markdown :deep(ul), .preview-markdown :deep(ol) { padding-left: 1.5em; margin: 0.5em 0; }
.preview-markdown :deep(li) { margin: 0.2em 0; }
.preview-markdown :deep(img) { max-width: 100%; border-radius: var(--cb-radius); }
.preview-markdown :deep(a) { color: var(--cb-primary); }
.preview-markdown :deep(hr) { border: 0; border-top: 1px solid var(--cb-border-light); margin: 1em 0; }

/* ── Shortcuts help ── */
.shortcuts-grid {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.sc-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 8px;
  background: var(--cb-bg-alt);
  font-size: 13px;
}
.sc-item kbd {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 24px;
  height: 24px;
  padding: 0 6px;
  border: 1px solid var(--cb-border);
  border-radius: 5px;
  background: var(--cb-surface);
  font-size: 12px;
  font-weight: 600;
  color: var(--cb-text-secondary);
  font-family: 'SFMono-Regular', Consolas, monospace;
  box-shadow: 0 1px 0 var(--cb-border);
}
.sc-item span {
  color: var(--cb-text);
  font-weight: 500;
}

@media (max-width: 768px) {
  .drive-search-banner { align-items: flex-start; flex-direction: column; padding: 10px 16px; }
  .drive-search-actions { width: 100%; flex-wrap: wrap; }
  .drive-files { padding: 16px; }
  .ai-search-error { align-items: flex-start; }
  .ai-result-card { grid-template-columns: auto minmax(0, 1fr); }
  .ai-result-actions { grid-column: 2; justify-self: start; }
  .ai-result-title-row { align-items: flex-start; gap: 5px; }
}
</style>
