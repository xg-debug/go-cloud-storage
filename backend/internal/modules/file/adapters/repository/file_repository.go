package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-cloud-storage/backend/pkg/filetypes"
	"go-cloud-storage/backend/pkg/utils"
	domain "go-cloud-storage/backend/internal/modules/file/domain"
)

type FileRepository interface {
	InitFolder(folder *domain.File) error

	GetFiles(ctx context.Context, userId int, parentId string, page, pageSize int, sortBy, sortOrder string) ([]domain.File, int64, error)
	GetFilesByCategory(ctx context.Context, userId int, fileType string, sortBy string, sortOrder string, page int, pageSize int) ([]domain.File, int64, error)

	GetRecentFiles(userId int, since time.Time) ([]domain.File, error)
	GetAllUserFiles(userId int) ([]domain.File, error)
	ListUserFilesByExtensions(ctx context.Context, userId int, extensions []string, offset, limit int) ([]domain.File, error)
	ListSubtreeFileIDs(ctx context.Context, userId int, folderId string, extensions []string, limit int) ([]string, error)

	CreateFile(file *domain.File) error
	GetFileById(id string) (*domain.File, error)
	GetFileByIds(fileIds []string) ([]domain.File, error)
	GetUserFileByID(userId int, fileId string) (*domain.File, error)
	GetFileByMD5(userId int, fileMD5 string) (*domain.File, error)
	UpdateFile(file *domain.File, updateFields map[string]interface{}) error
	UpdateFileNameById(fileId, newName string) error
	GetObjectKeysByIds(fileIds []string) ([]string, error)
	GetObjectKeysByIdsExcludeRefs(fileIds []string, keys []string) ([]string, error)
	GetObjectKeysByUserId(userId int) ([]string, error)

	SoftDeleteFile(db *gorm.DB, userId int, fileId string) error
	SoftDeleteFolder(db *gorm.DB, userId int, folderId string) ([]string, error)
	AddToRecycle(db *gorm.DB, recycleEntry *domain.RecycleBin) error
	DeletePermanent(db *gorm.DB, fileIds []string) error
	DeleteByUserId(db *gorm.DB, userId int) error

	MarkAsNotDeleted(db *gorm.DB, fileIds []string, userId *int) error

	CheckDuplicateName(userId int, parentId, name string) (bool, error)
	GetFileByParentAndName(ctx context.Context, userId int, parentId, name string) (*domain.File, error)
	RestoreFolder(folderId string) error

	CreateFolder(userId int, folderName string, parentId string) (*domain.File, error)
	ListUserFiles(userId int, parentId *string, page, pageSize int) ([]*domain.File, error)
	FindByHash(hash string) (*domain.File, error)
	RenameFile(userId int, fileId, newName string) error
	MoveFile(userId int, fileId, newParentId string) error

	GetAllFolders(ctx context.Context, userId int) ([]domain.File, error)
	CountFilesInFolder(ctx context.Context, userId int, folderId string) (int64, error)
	CountFilesInFolders(ctx context.Context, userId int, folderIds []string) (map[string]int64, error)
	RestoreSubtree(db *gorm.DB, folderId string) ([]string, error)
	SumSubtreeSize(ctx context.Context, folderId string) (int64, error)
	UpdateParent(ctx context.Context, userId int, id, parentId string) error
	IsSubFolder(ctx context.Context, userId int, sourceId, targetId string) (bool, error)
	GetAncestorNames(ctx context.Context, fileId string) ([]string, error)
}

type fileRepo struct {
	db *gorm.DB
}

func NewFileRepository(db *gorm.DB) FileRepository {
	return &fileRepo{db: db}
}

func (r *fileRepo) InitFolder(folder *domain.File) error {
	return r.db.Create(folder).Error
}

// 基础文件操作方法

// GetFiles 获取用户文件列表
func (r *fileRepo) GetFiles(ctx context.Context, userId int, parentId string, page, pageSize int, sortBy, sortOrder string) ([]domain.File, int64, error) {
	var files []domain.File
	var total int64

	query := r.db.WithContext(ctx).Where("user_id = ?", userId)
	query = query.Where("is_deleted = ?", false)
	if parentId != "" {
		query = query.Where("parent_id = ?", parentId)
	} else {
		query = query.Where("parent_id IS NULL")
	}

	if err := query.Model(&domain.File{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * pageSize

	orderClause := buildSortClause(sortBy, sortOrder)
	if err := query.Order(orderClause).Offset(offset).Limit(pageSize).Find(&files).Error; err != nil {
		return nil, 0, err
	}

	return files, total, nil
}

func buildSortClause(sortBy, sortOrder string) string {
	allowed := map[string]bool{"name": true, "size": true, "created_at": true, "updated_at": true}
	if !allowed[sortBy] {
		sortBy = "created_at"
	}
	if sortOrder != "asc" {
		sortOrder = "desc"
	}
	return "is_dir desc, " + sortBy + " " + sortOrder
}

// GetFilesByCategory 根据文件类型获取文件列表
func (r *fileRepo) GetFilesByCategory(ctx context.Context, userId int, fileType string, sortBy string, sortOrder string, page int, pageSize int) ([]domain.File, int64, error) {
	var files []domain.File
	var total int64

	query := r.db.WithContext(ctx).Where("user_id = ? AND is_dir = ? AND is_deleted = ?", userId, false, false)

	// 根据文件类型筛选
	if exts := filetypes.ExtensionsForCategory(fileType); len(exts) > 0 {
		query = query.Where("file_extension IN ?", exts)
	}

	// 计算总数
	if err := query.Model(&domain.File{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	allowedSortCols := map[string]bool{
		"name": true, "size": true, "created_at": true, "updated_at": true,
	}
	if !allowedSortCols[sortBy] {
		sortBy = "created_at"
	}
	if sortOrder == "asc" {
		query = query.Order(sortBy + " asc")
	} else {
		query = query.Order(sortBy + " desc")
	}

	// 分页
	offset := (page - 1) * pageSize
	if err := query.Offset(offset).Limit(pageSize).Find(&files).Error; err != nil {
		return nil, 0, err
	}

	return files, total, nil
}

func (r *fileRepo) GetRecentFiles(userId int, since time.Time) ([]domain.File, error) {
	var files []domain.File
	// 加 LIMIT 防止大用户一次拉全量（最近文件视图只展示前 500 条足够）
	if err := r.db.Where("user_id = ? AND is_dir = ? AND is_deleted = ? AND updated_at >= ?", userId, false, false, since).Order("updated_at DESC").Limit(500).Find(&files).Error; err != nil {
		return nil, err
	}
	return files, nil
}

// CreateFile 创建文件或文件夹：根据file.isDir
func (r *fileRepo) CreateFile(file *domain.File) error {
	return r.db.Create(file).Error
}

// GetFileById 根据id获取文件（包括软删除的文件）
func (r *fileRepo) GetFileById(id string) (*domain.File, error) {
	var file domain.File
	err := r.db.Where("id = ?", id).First(&file).Error
	return &file, err
}

func (r *fileRepo) GetFileByIds(fileIds []string) ([]domain.File, error) {
	var res []domain.File
	err := r.db.Where("id IN ?", fileIds).Find(&res).Error
	return res, err
}

// GetUserFileByID 获取用户文件(不包括软删除的文件)
func (r *fileRepo) GetUserFileByID(userId int, fileId string) (*domain.File, error) {
	var file domain.File
	err := r.db.Where("id = ? AND user_id = ? AND is_deleted = ?", fileId, userId, false).First(&file).Error
	return &file, err
}

// UpdateFile 更新文件信息
func (r *fileRepo) UpdateFile(file *domain.File, updateFields map[string]interface{}) error {
	return r.db.Model(file).Updates(updateFields).Error
}

func (r *fileRepo) UpdateFileNameById(fileId, newName string) error {
	return r.db.Model(&domain.File{}).Where("id = ?", fileId).Update("name", newName).Error
}

func (r *fileRepo) GetObjectKeysByIds(fileIds []string) ([]string, error) {
	var objectKeys []string
	err := r.db.Model(&domain.File{}).Select("oss_object_key").Where("id IN ?", fileIds).Find(&objectKeys).Error
	return objectKeys, err
}

// GetObjectKeysByIdsExcludeRefs 返回 objectKeys 中去掉仍被其他文件引用的 key。
// excludeFileIds 是即将被永久删除的文件 ID，不计入引用检查。
// 注意：不能过滤 is_deleted=0 —— 软删行（回收站中的文件）仍引用对象，
// 若忽略它们，跨用户秒传共享的对象可能在他人恢复文件前被误删。
func (r *fileRepo) GetObjectKeysByIdsExcludeRefs(fileIds []string, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	// 查询这些 key 中仍被其他（未物理删除的）文件引用的
	var stillReferenced []string
	err := r.db.Model(&domain.File{}).
		Select("oss_object_key").
		Where("oss_object_key IN ? AND id NOT IN ?", keys, fileIds).
		Group("oss_object_key").
		Pluck("oss_object_key", &stillReferenced).Error
	if err != nil {
		return nil, err
	}
	refSet := make(map[string]bool, len(stillReferenced))
	for _, k := range stillReferenced {
		refSet[k] = true
	}
	var result []string
	for _, k := range keys {
		if !refSet[k] {
			result = append(result, k)
		}
	}
	return result, nil
}

func (r *fileRepo) GetObjectKeysByUserId(userId int) ([]string, error) {
	var objectKeys []string
	err := r.db.Model(&domain.File{}).Select("oss_object_key").Where("user_id = ? AND is_deleted = ?", userId, true).Find(&objectKeys).Error
	return objectKeys, err
}

// SoftDeleteFile 软删除单个文件
func (r *fileRepo) SoftDeleteFile(db *gorm.DB, userId int, fileId string) error {
	return db.Model(&domain.File{}).
		Where("id = ? AND user_id = ?", fileId, userId).
		Updates(map[string]interface{}{
			"is_deleted":    1,
			"share_version": gorm.Expr("share_version + 1"),
		}).Error
}

// SoftDeleteFolder 递归软删除文件夹及其所有子孙节点
// 返回所有被删除的文件ID（包括文件夹自身）
func (r *fileRepo) SoftDeleteFolder(db *gorm.DB, userId int, folderId string) ([]string, error) {
	// 第一步：用递归 CTE 查出所有子孙节点 ID
	var ids []string
	err := db.Raw(`
		WITH RECURSIVE descendants AS (
			SELECT id FROM file WHERE id = ? AND user_id = ? AND is_deleted = 0
			UNION ALL
			SELECT f.id FROM file f
			INNER JOIN descendants d ON f.parent_id = d.id
			WHERE f.is_deleted = 0
		)
		SELECT id FROM descendants
	`, folderId, userId).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return ids, err
	}

	// 第二步：批量标记为已删除
	err = db.Model(&domain.File{}).
		Where("id IN ?", ids).
		Updates(map[string]interface{}{
			"is_deleted":    1,
			"share_version": gorm.Expr("share_version + 1"),
		}).Error
	return ids, err
}

func (r *fileRepo) DeletePermanent(db *gorm.DB, fileIds []string) error {
	return db.Where("id IN ?", fileIds).Delete(&domain.File{}).Error
}

func (r *fileRepo) DeleteByUserId(db *gorm.DB, userId int) error {
	return db.Where("user_id = ? AND is_deleted = ?", userId, true).Delete(&domain.File{}).Error
}

func (r *fileRepo) AddToRecycle(db *gorm.DB, recycleEntry *domain.RecycleBin) error {
	return db.Create(&recycleEntry).Error
}

// MarkAsNotDeleted 恢复文件（单个/多个） userId 传 nil 表示不限制用户
func (r *fileRepo) MarkAsNotDeleted(db *gorm.DB, fileIds []string, userId *int) error {
	if len(fileIds) == 0 {
		return nil
	}
	query := db.Model(&domain.File{})
	query = query.Where("id IN ?", fileIds)
	if userId != nil {
		query = query.Where("user_id = ?", *userId)
	}
	return query.Updates(map[string]interface{}{"is_deleted": false}).Error
}

// CheckDuplicateName 检查同级目录下是否存在同名文件
func (r *fileRepo) CheckDuplicateName(userId int, parentId, name string) (bool, error) {
	var count int64
	query := r.db.Model(&domain.File{}).
		Where("user_id = ? AND name = ? AND is_deleted = ?", userId, name, false)
	query = applyParentScope(query, parentId)
	err := query.Count(&count).Error
	return count > 0, err
}

// GetFileByParentAndName 根据 parentId + name 查找文件（用于复制时防重名）
func (r *fileRepo) GetFileByParentAndName(ctx context.Context, userId int, parentId, name string) (*domain.File, error) {
	var file domain.File
	query := r.db.WithContext(ctx).
		Where("user_id = ? AND name = ? AND is_deleted = ?", userId, name, false)
	query = applyParentScope(query, parentId)
	err := query.First(&file).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &file, nil
}

func (r *fileRepo) RestoreFolder(folderId string) error {
	// 递归恢复文件夹及其所有内容
	return r.db.Transaction(func(tx *gorm.DB) error {
		// 恢复文件夹本身
		if err := tx.Model(&domain.File{}).
			Where("id = ?", folderId).
			Update("is_deleted", false).Error; err != nil {
			return err
		}

		// 递归恢复所有子文件和子文件夹
		// 使用闭包实现递归CTE
		recursiveQuery := `
            WITH RECURSIVE children AS (
                SELECT id FROM file WHERE parent_id = ?
                UNION ALL
                SELECT f.id FROM file f
                INNER JOIN children c ON f.parent_id = c.id
            )
            UPDATE file SET is_deleted = false
            WHERE id IN (SELECT id FROM children)
        `

		return tx.Exec(recursiveQuery, folderId).Error
	})
}

// CreateFolder 创建目录
func (r *fileRepo) CreateFolder(userId int, folderName string, parentId string) (*domain.File, error) {
	var pId sql.NullString
	if parentId == "" {
		pId = sql.NullString{Valid: false} // NULL
	} else {
		pId = sql.NullString{String: parentId, Valid: true} // 有值
	}
	folder := &domain.File{
		Id:        utils.NewUUID(), // 需要实现生成Id的函数
		UserId:    userId,
		Name:      folderName,
		IsDir:     true,
		ParentId:  pId,
		Size:      0,
		SizeStr:   "-",
		CreatedAt: time.Now(),
	}
	err := r.db.Create(folder).Error
	return folder, err
}

// ListUserFiles 列出用户文件(不包括软删除的文件)
func (r *fileRepo) ListUserFiles(userId int, parentId *string, page, pageSize int) ([]*domain.File, error) {
	var files []*domain.File
	query := r.db.Where("user_id = ? AND is_deleted = ?", userId, false)
	if parentId == nil || *parentId == "" {
		query = query.Where("parent_id IS NULL")
	} else {
		query = query.Where("parent_id = ?", parentId)
	}
	err := query.Offset((page - 1) * pageSize).Limit(pageSize).Find(&files).Error
	return files, err
}

// FindByHash 根据文件哈希查找文件（用于去重）
func (r *fileRepo) FindByHash(hash string) (*domain.File, error) {
	var file domain.File
	err := r.db.Where("file_hash = ? AND is_deleted = ?", hash, false).First(&file).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &file, err
}

// RenameFile 重命名文件/目录
func (r *fileRepo) RenameFile(userId int, fileId, newName string) error {
	result := r.db.Model(&domain.File{}).
		Where("id = ? AND user_id = ? AND is_deleted = ?", fileId, userId, false).
		Update("name", newName)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("文件不存在或无权限")
	}
	return nil
}

// MoveFile 移动文件
func (r *fileRepo) MoveFile(userId int, fileId, newParentId string) error {
	return r.UpdateParent(context.Background(), userId, fileId, newParentId)
}

// GetAllUserFiles 获取用户所有文件（不包括已删除的）
func (r *fileRepo) GetAllUserFiles(userId int) ([]domain.File, error) {
	var files []domain.File
	err := r.db.Where("user_id = ? AND is_deleted = ?", userId, false).Find(&files).Error
	return files, err
}

func (r *fileRepo) ListUserFilesByExtensions(ctx context.Context, userId int, extensions []string, offset, limit int) ([]domain.File, error) {
	if userId <= 0 || len(extensions) == 0 {
		return nil, nil
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	var files []domain.File
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND is_dir = ? AND is_deleted = ? AND file_extension IN ?", userId, false, false, extensions).
		Order("updated_at DESC, id ASC").
		Offset(offset).
		Limit(limit).
		Find(&files).Error
	return files, err
}

func (r *fileRepo) ListSubtreeFileIDs(ctx context.Context, userId int, folderId string, extensions []string, limit int) ([]string, error) {
	folderId = strings.TrimSpace(folderId)
	if userId <= 0 || folderId == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 2000
	}
	if limit > 5000 {
		limit = 5000
	}
	query := `
		WITH RECURSIVE subtree AS (
			SELECT id FROM file WHERE id = ? AND user_id = ? AND is_dir = 1 AND is_deleted = 0
			UNION ALL
			SELECT f.id FROM file f
			INNER JOIN subtree s ON f.parent_id = s.id
			WHERE f.user_id = ? AND f.is_deleted = 0
		)
		SELECT f.id FROM file f
		INNER JOIN subtree s ON f.id = s.id
		WHERE f.user_id = ? AND f.is_dir = 0 AND f.is_deleted = 0
	`
	args := []any{folderId, userId, userId, userId}
	if len(extensions) > 0 {
		query += " AND f.file_extension IN ?"
		args = append(args, extensions)
	}
	query += " ORDER BY f.updated_at DESC, f.id ASC LIMIT ?"
	args = append(args, limit)

	var ids []string
	err := r.db.WithContext(ctx).Raw(query, args...).Scan(&ids).Error
	return ids, err
}

// GetFileByMD5 根据文件哈希查找当前用户已有文件（用于同用户秒传）
func (r *fileRepo) GetFileByMD5(userId int, fileMD5 string) (*domain.File, error) {
	var file domain.File
	err := r.db.Where("user_id = ? AND file_hash = ? AND is_dir = ? AND is_deleted = ?", userId, fileMD5, false, false).First(&file).Error
	return &file, err
}

// CountFilesInFolder 统计文件夹内的文件数量（不含子文件夹）
func (r *fileRepo) CountFilesInFolder(ctx context.Context, userId int, folderId string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&domain.File{}).
		Where("user_id = ? AND parent_id = ? AND is_deleted = ?", userId, folderId, false).
		Count(&count).Error
	return count, err
}

// CountFilesInFolders 一次查询多个文件夹的直接文件数（消除列表页 N+1 查询）
func (r *fileRepo) CountFilesInFolders(ctx context.Context, userId int, folderIds []string) (map[string]int64, error) {
	result := make(map[string]int64, len(folderIds))
	if len(folderIds) == 0 {
		return result, nil
	}
	type row struct {
		ParentId string
		Cnt      int64
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&domain.File{}).
		Select("parent_id, COUNT(*) as cnt").
		Where("user_id = ? AND parent_id IN ? AND is_deleted = ?", userId, folderIds, false).
		Group("parent_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, rw := range rows {
		result[rw.ParentId] = rw.Cnt
	}
	return result, nil
}

// RestoreSubtree 递归恢复文件夹及其全部子孙（is_deleted -> 0），返回受影响的所有文件 ID。
// 用于回收站"恢复文件夹"时同时恢复整棵子树，避免子文件滞留在回收站中被过期清理。
func (r *fileRepo) RestoreSubtree(db *gorm.DB, folderId string) ([]string, error) {
	var ids []string
	err := db.Raw(`
		WITH RECURSIVE descendants AS (
			SELECT id FROM file WHERE id = ?
			UNION ALL
			SELECT f.id FROM file f
			INNER JOIN descendants d ON f.parent_id = d.id
		)
		SELECT id FROM descendants
	`, folderId).Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if err := db.Model(&domain.File{}).
		Where("id IN ?", ids).
		Updates(map[string]interface{}{"is_deleted": false}).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// SumSubtreeSize 计算文件夹子树内所有文件的字节数之和（用于复制前配额预检）
func (r *fileRepo) SumSubtreeSize(ctx context.Context, folderId string) (int64, error) {
	var total sql.NullInt64
	err := r.db.WithContext(ctx).Raw(`
		WITH RECURSIVE descendants AS (
			SELECT id FROM file WHERE id = ?
			UNION ALL
			SELECT f.id FROM file f
			INNER JOIN descendants d ON f.parent_id = d.id
		)
		SELECT COALESCE(SUM(f2.size), 0) FROM file f2
		INNER JOIN descendants d ON f2.id = d.id
		WHERE f2.is_dir = 0 AND f2.is_deleted = 0
	`, folderId).Scan(&total).Error
	if err != nil {
		return 0, err
	}
	return total.Int64, nil
}

func (r *fileRepo) GetAllFolders(ctx context.Context, userId int) ([]domain.File, error) {
	var folders []domain.File
	err := r.db.WithContext(ctx).Where("user_id = ? AND is_dir = 1 AND is_deleted = 0", userId).Find(&folders).Error
	return folders, err
}

func (r *fileRepo) UpdateParent(ctx context.Context, userId int, id, parentId string) error {
	var parentValue interface{}
	if strings.TrimSpace(parentId) != "" {
		parentValue = parentId
	}
	result := r.db.WithContext(ctx).Model(&domain.File{}).
		Where("id = ? AND user_id = ? AND is_deleted = ?", id, userId, false).
		Update("parent_id", parentValue)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("文件不存在或无权限")
	}
	return nil
}

func applyParentScope(query *gorm.DB, parentId string) *gorm.DB {
	if strings.TrimSpace(parentId) == "" {
		return query.Where("parent_id IS NULL")
	}
	return query.Where("parent_id = ?", parentId)
}

// IsSubFolder 判断 targetId 是否在 sourceId 的子孙树内
func (r *fileRepo) IsSubFolder(ctx context.Context, userId int, sourceId, targetId string) (bool, error) {
	if sourceId == targetId {
		return true, nil
	}

	var count int64
	err := r.db.WithContext(ctx).Raw(`
		WITH RECURSIVE descendants AS (
			SELECT id FROM file WHERE id = ? AND user_id = ? AND is_deleted = 0
			UNION ALL
			SELECT f.id FROM file f
			INNER JOIN descendants d ON f.parent_id = d.id
			WHERE f.user_id = ? AND f.is_deleted = 0
		)
		SELECT COUNT(*) FROM descendants WHERE id = ?
	`, sourceId, userId, userId, targetId).Scan(&count).Error

	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetAncestorNames 用递归 CTE 一次查询所有祖先目录名（从根到直接父目录）
// 比逐级循环查询减少 N-1 次数据库往返
func (r *fileRepo) GetAncestorNames(ctx context.Context, fileId string) ([]string, error) {
	var names []string
	err := r.db.WithContext(ctx).Raw(`
		WITH RECURSIVE ancestors AS (
			SELECT id, name, parent_id FROM file WHERE id = ?
			UNION ALL
			SELECT f.id, f.name, f.parent_id FROM file f
			INNER JOIN ancestors a ON f.id = a.parent_id
		)
		SELECT name FROM ancestors WHERE name != '/'
	`, fileId).Scan(&names).Error
	return names, err
}
