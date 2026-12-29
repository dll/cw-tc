import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import CoverThumb from './CoverThumb.vue'
import { classifyCover } from '@/composables/useCourseCover'

const { fetchCourseCoverPreview } = vi.hoisted(() => ({
  fetchCourseCoverPreview: vi.fn(),
}))

vi.mock('@/api/client', () => ({ fetchCourseCoverPreview }))

describe('classifyCover（纯函数）', () => {
  it('无封面 → none', () => {
    expect(classifyCover('published', null)).toBe('none')
    expect(classifyCover('unpublished', undefined)).toBe('none')
  })
  it('已发布有封面 → public', () => {
    expect(classifyCover('published', 'https://x/api/v1/courses/A/cover')).toBe('public')
  })
  it('未发布有封面 → preview（绝不当作公开资源）', () => {
    expect(classifyCover('unpublished', 'https://x/api/v1/course-covers/A/preview')).toBe('preview')
    expect(classifyCover('approved', 'https://x/api/v1/course-covers/A/preview')).toBe('preview')
  })
})

describe('CoverThumb 组件：受控鉴权取图', () => {
  beforeEach(() => {
    fetchCourseCoverPreview.mockReset()
    // jsdom 未实现 URL.createObjectURL，测试中替换为 stub。
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(() => 'blob:mock-1'),
    })
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('无封面显示占位，不发鉴权请求', async () => {
    const wrapper = mount(CoverThumb, { props: { code: 'COVER01', status: 'unpublished', coverUrl: null } })
    await flushPromises()
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toContain('暂无封面')
    expect(fetchCourseCoverPreview).not.toHaveBeenCalled()
  })

  it('已发布课程直接使用公开地址，不发鉴权请求', async () => {
    const publicUrl = 'https://pub.example/api/v1/courses/COVER01/cover'
    const wrapper = mount(CoverThumb, { props: { code: 'COVER01', status: 'published', coverUrl: publicUrl } })
    await flushPromises()
    expect(wrapper.find('img').attributes('src')).toBe(publicUrl)
    expect(fetchCourseCoverPreview).not.toHaveBeenCalled()
  })

  it('未发布课程走受控鉴权取图并转 object URL，token 不进 URL', async () => {
    fetchCourseCoverPreview.mockResolvedValue(new Blob(['x'], { type: 'image/png' }))
    const wrapper = mount(CoverThumb, {
      props: { code: 'COVER01', status: 'unpublished', coverUrl: 'https://pub.example/api/v1/course-covers/COVER01/preview' },
    })
    await flushPromises()
    expect(fetchCourseCoverPreview).toHaveBeenCalledWith('COVER01')
    const src = wrapper.find('img').attributes('src')
    expect(src).toBe('blob:mock-1')
    expect(src).not.toContain('token')
    expect(src).not.toContain('Bearer')
    expect(src).not.toContain('preview')
  })
})
