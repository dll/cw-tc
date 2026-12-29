export type CoverKind = 'none' | 'public' | 'preview'

/**
 * 封面展示分类：
 *   - 无封面 → 'none'（占位）
 *   - 已发布 → 'public'（公开地址，可直接 <img> 加载）
 *   - 其余状态 → 'preview'（鉴权预览，须用带 Bearer 的受控取图 + object URL）
 *
 * 未发布课程绝不把封面当公开资源直接 <img> 加载（缺 Bearer 会得到 401），
 * 也绝不把 token 拼进 URL。
 */
export function classifyCover(status: string, coverUrl: string | null | undefined): CoverKind {
  if (!coverUrl) return 'none'
  return status === 'published' ? 'public' : 'preview'
}
