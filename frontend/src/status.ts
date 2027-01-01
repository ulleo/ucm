export const scanCleanup = '确认原件缺失，且未登记 CBZ 或登记的 CBZ 也已确认丢失时，会清理对应记录。'

export const states = {
  pending: { label: '待整理', color: 'bg-amber-50 text-amber-800' },
  organized: { label: '已整理', color: 'bg-sky-50 text-sky-800' },
  packed: { label: '已入库', color: 'bg-emerald-50 text-emerald-800' },
  error: { label: '有错误', color: 'bg-rose-50 text-rose-800' },
}

export const packFilters = { warning: '打包有警告', original: '保留原图' }
