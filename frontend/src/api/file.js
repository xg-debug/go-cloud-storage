import request from '@/utils/request'
import { buildApiUrl } from '@/config/runtime'
import axios from 'axios'

// 文件列表：获取指定父目录下的文件/文件夹
export const listFiles = (data) => {
    return request({
        url: '/file/list',
        method: 'post',
        data
    })
}

// 新建文件夹
export const createFolder = (data) => {
    return request({
        url: '/file/create-folder',
        method: 'post',
        data
    })
}


// 文件预览：获取文件可预览链接：
export const previewFile = (fileId) => {
    return request({
        url: `/file/preview/${fileId}`,
        method: 'get'
    }).then(data => data.proxy_path ? { ...data, file_url: buildApiUrl(data.proxy_path) } : data)
}

// 文件下载：获取下载链接或者直接触发下载
export const downloadFile = (fileId) => {
    return request({
        url: `/file/download/${fileId}`,
        method: 'get',
        responseType: 'blob'
    })
}

// 获取下载策略和预签名直链
export const getDownloadInfo = (fileId) => {
    return request({
        url: `/file/download-info/${fileId}`,
        method: 'get'
    })
}

// 删除文件
export const deleteFile = (fileId) => {
    return request({
        url: `/file/${fileId}`,
        method: 'delete'
    })
}

// 重命名文件
export const renameFile = (fileId, newName) => {
    return request({
        url: '/file/rename',
        method: 'post',
        data: {fileId: fileId, newName: newName}
    })
}

// 获取最近文件
export const getRecentFiles = (timeRange) => {
    return request({
        url: '/file/recent',
        method: 'get',
        params: { timeRange: timeRange }
    })
}

// 获取分类下的文件列表（按文件类型：图片、视频、音频、文档）
export const getFilesByCategory = (data) => {
    return request({
        url: '/category/files',
        method: 'post',
        data
    })
}

// 搜索文件
export const searchFiles = (data) => {
    return request({
        url: '/file/search',
        method: 'post',
        data
    })
}

// 获取搜索历史
export const getSearchHistory = () => {
    return request({
        url: '/file/search/history',
        method: 'get'
    })
}

// 删除搜索历史
export const deleteSearchHistory = (keyword) => {
    return request({
        url: '/file/search/history',
        method: 'delete',
        params: { keyword }
    })
}

// 获取文件夹树结构
export const getFolderTree = () => {
    return request({
        url: '/file/folders/tree',
        method: 'get'
    })
}

// 移动文件
export const moveFile = (data) => {
    return request({
        url: '/file/move',
        method: 'post',
        data
    })
}

// 批量删除（移至回收站）
export const batchDeleteFiles = (fileIds) => {
    return request({
        url: '/file/batch-delete',
        method: 'post',
        data: { fileIds }
    })
}

// 批量移动
export const batchMoveFiles = (fileIds, targetFolderId) => {
    return request({
        url: '/file/batch-move',
        method: 'post',
        data: { fileIds, targetFolderId }
    })
}

// 幂等创建上传所需的嵌套文件夹路径
export const ensureFolderPath = (parentId, relativePath) => {
    return request({
        url: '/file/ensure-folder-path',
        method: 'post',
        data: { parentId, relativePath }
    })
}


/**
 * 标准上传文件(使用FormData)
 * @param {FormData} formData - 包含文件和元数据的 FormData 对象
 * @param {function} onUploadProgress - 进度回调函数
 */
export const uploadFile = (formData, onUploadProgress, config = {}) => {
    // formData 内部结构应该是:
    // formData.append('file', fileObject);
    // formData.append('parentId', currentParentId);
    return request({
        url: '/file/upload',
        method: 'post',
        data: formData,
        headers: {'Content-Type': 'multipart/form-data'},
        timeout: 2 * 60 * 1000, // 2分钟超时
        onUploadProgress,
        ...config
    })
}

/**
 * 初始化分片上传任务
 * @param {object} data - {fileHash: string, fileName: string, parentId: string, fileSize: int64}
 */
export const chunkUploadInit = (data, config = {}) => request({
    url: '/file/chunk/init',
    method: 'post',
    data,
    ...config
})

/**
 * 上传单个分片
 * @param {FormData} formData - 包含 chunkIndex, fileHash, file Blob 的 FormData
 * @param {function} onUploadProgress - 进度回调函数
 */
export const chunkUploadPart = (formData, onUploadProgress, config = {}) => {
    return request({
        url: '/file/chunk/upload',
        method: 'post',
        data: formData,
        headers: {'Content-Type': 'multipart/form-data'},
        onUploadProgress,
        ...config
    })
}

export const chunkUploadSign = (fileHash, chunkIndex, config = {}) => request({
    url: '/file/chunk/sign',
    method: 'post',
    data: {fileHash, chunkIndex},
    ...config
})

// Upload bytes straight to object storage. Authentication cookies and CSRF
// headers must not be forwarded to the presigned object-store origin.
export const uploadChunkDirect = async (url, chunk, onUploadProgress, config = {}) => {
    const response = await axios.put(url, chunk, {
        headers: {'Content-Type': 'application/octet-stream'},
        withCredentials: false,
        timeout: 30 * 60 * 1000,
        onUploadProgress,
        signal: config.signal
    })
    const etag = response.headers?.get?.('etag') || response.headers?.etag
    if (!etag) throw new Error('对象存储未返回分片 ETag')
    return String(etag).replace(/^"|"$/g, '')
}

export const chunkUploadConfirm = (data, config = {}) => request({
    url: '/file/chunk/confirm',
    method: 'post',
    data,
    ...config
})

/**
 * 完成分片合并
 * @param {object} data - {fileHash: string, fileName: string, parentId: string, fileSize: int64}
 */
export const chunkUploadMerge = (data, config = {}) => {
    return request({
        url: '/file/chunk/merge',
        method: 'post',
        data,
        ...config
    })
}

/**
 * 取消分片上传任务
 * @param {object} data - {fileHash: string}
 */
export const chunkUploadCancel = (fileHash, config = {}) => request({
    url: '/file/chunk/cancel',
    method: 'post',
    data: { fileHash },
    ...config
})

/**
 * 创建批量下载任务，后端生成临时 ZIP 对象并返回预签名下载 URL
 * @param {string[]} fileIds
 */
export const createBatchDownload = (fileIds) => {
    return request({
        url: '/file/download-batch',
        method: 'post',
        data: { fileIds }
    })
}

/**
 * 获取重复文件
 */
export const getDuplicateFiles = () => {
    return request({
        url: '/file/duplicates',
        method: 'get'
    })
}
