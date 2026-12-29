<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { ElMessage, ElMessageBox, type UploadFile } from 'element-plus'
import { listTeacherCourses, createTeacherCourse, updateTeacherCourse, deleteTeacherCourse, submitCourse, listPublicMajors, createContentRequest, listMyContentRequests, getTeacherCourseContent, addTeacherLecture, uploadTeacherAsset, deleteTeacherAsset, uploadTeacherCover, deleteTeacherCover, type AdminCourse, type ContentRequestItem, type MajorItem, type TeacherCourseContent } from '@/api/client'

const rows = ref<AdminCourse[]>([])
const loading = ref(false)
const majors = ref<MajorItem[]>([])

const statusLabel: Record<string, string> = {
  proposed: '草稿', building: '建设中', submitted: '待审', rejected: '已驳回',
  approved: '待上架', published: '已上架', unpublished: '已下架',
}

async function load() {
  loading.value = true
  try {
    rows.value = await listTeacherCourses()
  } finally {
    loading.value = false
  }
}
async function loadMajors() {
  majors.value = await listPublicMajors().catch(() => [])
}
onMounted(() => {
  load()
  loadMajors()
})


// 内容管理：讲次 + 资源上传（HTML / MP4 / Markdown / 课件 / 代码）
const contentVisible = ref(false)
const contentLoading = ref(false)
const contentTarget = ref<AdminCourse | null>(null)
const content = ref<TeacherCourseContent | null>(null)
const newLectureTitle = ref('')
const uploadNo = ref<number | null>(null)
const uploadKind = ref('')
const uploadTitle = ref('')
const uploadFile = ref<File | null>(null)

async function openContent(row: AdminCourse) {
  contentTarget.value = row
  contentVisible.value = true
  contentLoading.value = true
  content.value = null
  newLectureTitle.value = ''
  try {
    content.value = await getTeacherCourseContent(row.course_code)
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '内容读取失败')
    contentVisible.value = false
  } finally {
    contentLoading.value = false
  }
}

async function refreshContent() {
  if (!contentTarget.value) return
  content.value = await getTeacherCourseContent(contentTarget.value.course_code)
}

async function addLecture() {
  if (!contentTarget.value || !newLectureTitle.value.trim()) return
  try {
    await addTeacherLecture(contentTarget.value.course_code, { title: newLectureTitle.value.trim(), is_preview: false })
    newLectureTitle.value = ''
    await refreshContent()
    ElMessage.success('已新增讲次')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '新增讲次失败')
  }
}

function onPickFile(event: Event) {
  const input = event.target as HTMLInputElement
  uploadFile.value = input.files?.[0] ?? null
}

async function submitUpload() {
  if (!contentTarget.value || !uploadNo.value || !uploadFile.value) {
    ElMessage.warning('请选择讲次与文件')
    return
  }
  try {
    await uploadTeacherAsset(contentTarget.value.course_code, uploadNo.value, uploadKind.value, uploadTitle.value, uploadFile.value)
    uploadFile.value = null
    uploadTitle.value = ''
    uploadFile.value = null
    await refreshContent()
    ElMessage.success('资源已上传')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '上传失败')
  }
}

async function removeAsset(lectureNo: number, assetId: number) {
  if (!contentTarget.value) return
  try {
    await ElMessageBox.confirm('确认删除该资源？', '删除资源', { type: 'warning' })
    await deleteTeacherAsset(contentTarget.value.course_code, lectureNo, assetId)
    await refreshContent()
  } catch (e) {
    if (e instanceof Error && e.message !== 'cancel') ElMessage.error(e.message)
  }
}
const dialogVisible = ref(false)
const form = ref({ course_code: '', name: '', line: 'main', major_id: null as number | null, intro: '' })

async function onCreate() {
  if (!form.value.name.trim() || !form.value.course_code.trim()) {
    ElMessage.warning('请输入课程名与课程码')
    return
  }
  try {
    await createTeacherCourse({
      course_code: form.value.course_code.trim(),
      name: form.value.name.trim(),
      line: form.value.line,
      major_id: form.value.major_id,
      intro: form.value.intro,
    })
    ElMessage.success('草稿已创建')
    dialogVisible.value = false
    form.value = { course_code: '', name: '', line: 'main', major_id: null, intro: '' }
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '创建失败')
  }
}

// 编辑课程（名称/简介/主线/专业分类；课程码创建后不可改）
const editVisible = ref(false)
const editCode = ref('')
const editForm = ref({ name: '', line: 'main', major_id: null as number | null, intro: '' })

function openEdit(row: AdminCourse) {
  editCode.value = row.course_code
  editForm.value = { name: row.name, line: row.line, major_id: row.major_id, intro: row.intro ?? '' }
  editVisible.value = true
}

async function submitEdit() {
  if (!editForm.value.name.trim()) {
    ElMessage.warning('请输入课程名')
    return
  }
  try {
    await updateTeacherCourse(editCode.value, {
      name: editForm.value.name.trim(),
      line: editForm.value.line,
      major_id: editForm.value.major_id,
      intro: editForm.value.intro,
    })
    ElMessage.success('已保存')
    editVisible.value = false
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '保存失败')
  }
}

async function onSubmit(row: AdminCourse) {
  await ElMessageBox.confirm(`提交「${row.name}」送审？提交后由管理员六维审核。`, '提交审核', { type: 'warning' })
  try {
    await submitCourse(row.course_code)
    ElMessage.success('已提交送审')
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '提交失败')
  }
}

async function onDelete(row: AdminCourse) {
  await ElMessageBox.confirm(`确认删除「${row.name}」？删除后不可恢复。`, '删除课程', { type: 'warning', confirmButtonText: '删除' })
  try {
    await deleteTeacherCourse(row.course_code)
    ElMessage.success('已删除')
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '删除失败')
  }
}

// —— 下架 / 紧急纠错申请（教师无直接下架权限）——
const requestVisible = ref(false)
const requestTarget = ref<AdminCourse | null>(null)
const requestForm = ref({ kind: 'offline', reason_kind: 'content_error', reason_text: '' })
const myRequestsVisible = ref(false)
const myRequests = ref<ContentRequestItem[]>([])

function openRequest(row: AdminCourse) {
  requestTarget.value = row
  requestForm.value = { kind: 'offline', reason_kind: 'content_error', reason_text: '' }
  requestVisible.value = true
}

async function submitRequest() {
  const target = requestTarget.value
  if (!target) return
  try {
    await ElMessageBox.confirm(
      requestForm.value.kind === 'urgent_fix'
        ? '紧急纠错会通知管理员，并在处理前暂停该课程的新测评/发证；已购学员仍可学习。确认提交？'
        : '下架申请将进入管理员待办，由管理员批准后执行。确认提交？',
      '提交申请',
      { type: 'warning' },
    )
    await createContentRequest(target.course_code, requestForm.value)
    ElMessage.success('申请已提交，等待管理员处理')
    requestVisible.value = false
  } catch (e) {
    if (e instanceof Error && e.message !== 'cancel') ElMessage.error(e.message)
  }
}

async function openMyRequests() {
  try {
    myRequests.value = await listMyContentRequests()
    myRequestsVisible.value = true
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '申请记录加载失败')
  }
}

// —— 课程封面（教师只能改自己授课课程） ——
const coverVisible = ref(false)
const coverTarget = ref<AdminCourse | null>(null)
const coverUploading = ref(false)
const coverStamp = ref(Date.now())

function coverSrc(row: AdminCourse): string {
  if (!row.cover_url) return ''
  return `${row.cover_url}?v=${coverStamp.value}`
}

function openCover(row: AdminCourse) {
  coverTarget.value = row
  coverVisible.value = true
}

async function onCoverSelected(file: UploadFile) {
  const target = coverTarget.value
  const raw = file.raw
  if (!target || !raw) return
  if (raw.size > 5 * 1024 * 1024) {
    ElMessage.error('封面不得超过 5MB')
    return
  }
  coverUploading.value = true
  try {
    await uploadTeacherCover(target.course_code, raw)
    ElMessage.success('封面已更新')
    coverStamp.value = Date.now()
    coverVisible.value = false
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '封面上传失败')
  } finally {
    coverUploading.value = false
  }
}

async function removeCover() {
  const target = coverTarget.value
  if (!target) return
  try {
    await deleteTeacherCover(target.course_code)
    ElMessage.success('封面已移除')
    coverStamp.value = Date.now()
    coverVisible.value = false
    load()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '封面移除失败')
  }
}
</script>

<template>
  <el-card>
    <template #header>
      我的课程
      <el-button type="primary" size="small" style="float: right" @click="dialogVisible = true">新建课程</el-button>
      <el-button size="small" style="float: right; margin-right: 8px" @click="openMyRequests">下架申请记录</el-button>
    </template>
    <el-table v-loading="loading" :data="rows" stripe>
      <el-table-column prop="course_code" label="课程码" width="200" />
      <el-table-column label="课程名">
        <template #default="{ row }">
          <div class="course-cell">
            <img v-if="row.cover_url" :src="coverSrc(row)" class="course-cover-thumb" alt="封面" />
            <div v-else class="course-cover-empty">无封面</div>
            <span>{{ row.name }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="状态" width="100">
        <template #default="{ row }">{{ statusLabel[row.status] ?? row.status }}</template>
      </el-table-column>
      <el-table-column label="操作" width="470">
        <template #default="{ row }">
          <el-button size="small" type="success" plain @click="openContent(row)">内容</el-button>
          <el-button size="small" @click="openCover(row)">封面</el-button>
          <el-button v-if="row.status === 'proposed' || row.status === 'rejected'" size="small" @click="openEdit(row)">
            编辑
          </el-button>
          <el-button v-if="row.status === 'proposed' || row.status === 'rejected'" size="small" type="primary" @click="onSubmit(row)">
            提交审核
          </el-button>
          <el-button v-if="row.status === 'proposed' || row.status === 'rejected'" size="small" type="danger" @click="onDelete(row)">
            删除
          </el-button>
          <el-button v-if="row.status === 'published'" size="small" type="warning" @click="openRequest(row)">
            申请下架
          </el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-dialog v-model="coverVisible" :title="`课程封面 · ${coverTarget?.name ?? ''}`" width="520px">
      <div class="cover-dialog">
        <img v-if="coverTarget?.cover_url" :src="coverSrc(coverTarget)" class="cover-dialog-img" alt="封面预览" />
        <div v-else class="cover-dialog-empty">该课程还没有封面，学生端课程广场与详情页将不显示封面图。</div>
        <div class="cover-dialog-hint">
          支持 JPG / PNG / WebP，单张不超过 5MB；建议 3:2 横图（如 1200×800）。上传后学生端立即可见。
        </div>
      </div>
      <template #footer>
        <el-upload
          :show-file-list="false"
          :auto-upload="false"
          accept="image/jpeg,image/png,image/webp"
          :on-change="onCoverSelected"
        >
          <el-button type="primary" :loading="coverUploading">
            {{ coverTarget?.cover_url ? '更换封面' : '上传封面' }}
          </el-button>
        </el-upload>
        <el-button v-if="coverTarget?.cover_url" type="danger" plain @click="removeCover">移除封面</el-button>
        <el-button @click="coverVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="dialogVisible" title="新建课程（platform 事实源）" width="480px">
      <el-form label-position="top">
        <el-form-item label="课程码（唯一，创建后不可改）">
          <el-input v-model="form.course_code" placeholder="如 TC-101、DB-ADV" />
        </el-form-item>
        <el-form-item label="课程名">
          <el-input v-model="form.name" />
        </el-form-item>
        <el-form-item label="主线/辅线">
          <el-select v-model="form.line">
            <el-option label="主线" value="main" />
            <el-option label="辅线" value="aux" />
          </el-select>
        </el-form-item>
        <el-form-item label="专业分类（送审前必填）">
          <el-select v-model="form.major_id" placeholder="请选择专业分类" style="width: 100%">
            <el-option v-for="m in majors" :key="m.id" :label="m.name" :value="m.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="简介">
          <el-input v-model="form.intro" type="textarea" :rows="3" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" @click="onCreate">创建草稿</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="editVisible" title="编辑课程" width="480px">
      <el-form label-position="top">
        <el-form-item label="课程码">
          <el-input :model-value="editCode" disabled />
        </el-form-item>
        <el-form-item label="课程名">
          <el-input v-model="editForm.name" />
        </el-form-item>
        <el-form-item label="主线/辅线">
          <el-select v-model="editForm.line">
            <el-option label="主线" value="main" />
            <el-option label="辅线" value="aux" />
          </el-select>
        </el-form-item>
        <el-form-item label="专业分类">
          <el-select v-model="editForm.major_id" placeholder="请选择专业分类" style="width: 100%">
            <el-option v-for="m in majors" :key="m.id" :label="m.name" :value="m.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="简介">
          <el-input v-model="editForm.intro" type="textarea" :rows="3" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" @click="submitEdit">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="requestVisible" title="下架 / 紧急纠错申请" width="480px">
      <el-form label-position="top">
        <el-form-item label="课程">
          <el-input :model-value="requestTarget?.name" disabled />
        </el-form-item>
        <el-form-item label="申请类型">
          <el-select v-model="requestForm.kind" style="width: 100%">
            <el-option label="下架申请" value="offline" />
            <el-option label="紧急纠错（暂停新测评/发证）" value="urgent_fix" />
          </el-select>
        </el-form-item>
        <el-form-item label="原因类别">
          <el-select v-model="requestForm.reason_kind" style="width: 100%">
            <el-option label="内容错误" value="content_error" />
            <el-option label="教材变更" value="material_change" />
            <el-option label="个人原因" value="personal" />
            <el-option label="其他" value="other" />
          </el-select>
        </el-form-item>
        <el-form-item label="说明">
          <el-input v-model="requestForm.reason_text" type="textarea" :rows="3" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="requestVisible = false">取消</el-button>
        <el-button type="primary" @click="submitRequest">提交申请</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="myRequestsVisible" title="我的下架申请" width="720px">
      <el-table :data="myRequests" size="small">
        <el-table-column prop="course_name" label="课程" />
        <el-table-column label="类型" width="110">
          <template #default="{ row }">{{ row.kind === 'urgent_fix' ? '紧急纠错' : '下架申请' }}</template>
        </el-table-column>
        <el-table-column label="状态" width="100">
          <template #default="{ row }">{{ row.status === 'pending' ? '待处理' : row.status === 'approved' ? '已批准' : '已驳回' }}</template>
        </el-table-column>
        <el-table-column prop="created_at" label="申请时间" width="180" />
      </el-table>
      <el-empty v-if="!myRequests.length" description="暂无申请记录" />
    </el-dialog>

    <el-drawer v-model="contentVisible" :title="contentTarget ? `课程内容 · ${contentTarget.name}` : '课程内容'" size="72%">
      <div v-loading="contentLoading">
        <template v-if="content">
          <el-alert
            type="info"
            :closable="false"
            show-icon
            :title="content.editable ? '可编辑：新增讲次、上传 HTML / MP4 / Markdown / 课件 / 代码资源' : '当前状态只读（已提交 / 已上架课程请走版本或下架申请）'"
            style="margin-bottom: 12px"
          />
          <template v-if="content.editable">
            <div style="display: flex; gap: 12px; margin-bottom: 12px">
              <el-input v-model="newLectureTitle" placeholder="新讲次标题" style="width: 260px" />
              <el-button type="primary" @click="addLecture">新增讲次</el-button>
            </div>
            <el-form :inline="true" style="margin-bottom: 12px">
              <el-form-item label="讲次">
                <el-select v-model="uploadNo" placeholder="选择讲次" style="width: 140px">
                  <el-option v-for="l in content.lectures" :key="l.id" :label="`第 ${l.no} 讲`" :value="l.no" />
                </el-select>
              </el-form-item>
              <el-form-item label="类型">
                <el-select v-model="uploadKind" placeholder="按扩展名推断" clearable style="width: 150px">
                  <el-option label="视频 MP4" value="video" />
                  <el-option label="音频" value="audio" />
                  <el-option label="HTML" value="html" />
                  <el-option label="Markdown" value="markdown" />
                  <el-option label="课件" value="slide" />
                  <el-option label="代码" value="code" />
                </el-select>
              </el-form-item>
              <el-form-item label="标题">
                <el-input v-model="uploadTitle" placeholder="可留空" style="width: 160px" />
              </el-form-item>
              <el-form-item label="文件">
                <input type="file" @change="onPickFile" />
              </el-form-item>
              <el-form-item>
                <el-button type="success" @click="submitUpload">上传资源</el-button>
              </el-form-item>
            </el-form>
            <el-alert
              type="warning"
              :closable="false"
              title="单个 HTML 文件按自包含页面处理；带 assets/ 的完整 HTML 包请使用管理员「课程导入」。MP4 / 音频配置 COS 时自动上传 COS。"
              style="margin-bottom: 12px"
            />
          </template>

          <el-empty v-if="!content.lectures.length" description="还没有讲次" />
          <div v-for="lecture in content.lectures" :key="lecture.id" style="margin-bottom: 16px">
            <h4>第 {{ lecture.no }} 讲 · {{ lecture.title }} <el-tag v-if="lecture.is_preview" size="small">试学</el-tag></h4>
            <el-table :data="lecture.assets" size="small">
              <el-table-column prop="title" label="资源" min-width="160" />
              <el-table-column prop="kind" label="类型" width="110" />
              <el-table-column prop="storage_key" label="存储键" min-width="260" />
              <el-table-column label="大小" width="100">
                <template #default="{ row }">{{ (row.size_bytes / 1024).toFixed(1) }} KB</template>
              </el-table-column>
              <el-table-column v-if="content.editable" label="操作" width="100">
                <template #default="{ row }">
                  <el-button size="small" type="danger" plain @click="removeAsset(lecture.no, row.id)">删除</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>
        </template>
      </div>
    </el-drawer>
  </el-card>
</template>

<style scoped>
.course-cell {
  display: flex;
  gap: 10px;
  align-items: center;
}
.course-cover-thumb {
  width: 64px;
  height: 44px;
  object-fit: cover;
  border-radius: 4px;
  flex: none;
  background: var(--el-fill-color-light);
}
.course-cover-empty {
  width: 64px;
  height: 44px;
  flex: none;
  border-radius: 4px;
  border: 1px dashed var(--el-border-color);
  color: var(--el-text-color-placeholder);
  font-size: 11px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.cover-dialog {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.cover-dialog-img {
  width: 100%;
  max-height: 260px;
  object-fit: cover;
  border-radius: 8px;
}
.cover-dialog-empty {
  padding: 24px 12px;
  text-align: center;
  color: var(--el-text-color-secondary);
  border: 1px dashed var(--el-border-color);
  border-radius: 8px;
  font-size: 13px;
}
.cover-dialog-hint {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
