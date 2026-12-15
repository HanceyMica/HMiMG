// 相册可见性（后端 Album.Visibility）到界面文案/颜色的映射
// 后台、图库、相册页与上传弹窗共用，避免各处重复维护同一份对照表

/** 完整名称的 i18n 键：共享相册 / 公开隐私相册 / 全隐私相册 */
export const visibilityLabelKey = (visibility) => ({
  shared: 'admin.visShared',
  dropbox: 'admin.visDropbox',
  private: 'admin.visPrivate'
}[visibility] || 'admin.visPrivate')

/** 短标签的 i18n 键（用于卡片角标），全隐私相册不显示角标 */
export const visibilityChipKey = (visibility) => ({
  shared: 'manage.sharedChip',
  dropbox: 'manage.dropboxChip'
}[visibility] || '')

/** 角标颜色 */
export const visibilityChipColor = (visibility) => ({
  shared: 'primary',
  dropbox: 'secondary'
}[visibility] || 'default')
