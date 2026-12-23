import request from '@/utils/request'

// 创建分享
export const createShare = (data) => {
    return request({
        url: '/share',
        method: 'post',
        data
    })
}

// 获取用户分享列表
export const getUserShares = (params) => {
    return request({
        url: '/share',
        method: 'get',
        params
    })
}

// 获取分享详情
export const getShareDetail = (shareId) => {
    return request({
        url: `/share/${shareId}`,
        method: 'get'
    })
}

// 更新分享设置
export const updateShare = (shareId, data) => {
    return request({
        url: `/share/${shareId}`,
        method: 'put',
        data
    })
}

// 取消分享
export const cancelShare = (shareId) => {
    return request({
        url: `/share/${shareId}/cancel`,
        method: 'put'
    })
}

// 访问分享（公开接口）
export const accessShare = (token, code) => {
    return request({
        url: `/s/${token}`,
        method: 'get',
        params: { code }
    })
}

// 浏览文件夹分享中的目录内容（公开接口）
export const listSharedFolder = (token, code, folderId = '', page = 1, pageSize = 100) => {
    const params = { page, pageSize }
    if (code) params.code = code
    if (folderId) params.folderId = folderId
    return request({
        url: `/s/${token}/files`,
        method: 'get',
        params
    })
}

// 预览文件夹分享中的单个文件（公开接口）
export const previewSharedFile = (token, code, fileId) => {
    const params = { fileId }
    if (code) params.code = code
    return request({
        url: `/s/${token}/preview`,
        method: 'get',
        params
    })
}

// 下载分享文件（公开接口；文件夹分享需传 fileId）
export const downloadSharedFile = (token, code, fileId = '') => {
    const params = {}
    if (code) params.code = code
    if (fileId) params.fileId = fileId
    return request({
        url: `/s/${token}/download`,
        method: 'get',
        params
    })
}
