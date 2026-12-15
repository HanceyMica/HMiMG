<template>
  <div v-if="album">
    <div class="d-flex align-center mb-4 flex-wrap">
      <v-btn icon="mdi-arrow-left" variant="text" @click="$router.back()"></v-btn>
      <h1 class="ml-2">{{ album.name }}</h1>
      <!-- 可见性标识：共享 / 公开隐私相册对其他用户开放，全隐私相册不显示 -->
      <v-chip
        v-if="album.visibility && album.visibility !== 'private'"
        size="small"
        variant="tonal"
        :color="visibilityChipColor(album.visibility)"
        class="ml-3"
      >
        {{ $t(visibilityLabelKey(album.visibility)) }}
      </v-chip>
      <v-spacer></v-spacer>
      <!-- 有上传权限（属主、管理员、或相册已开放）即可直接向当前相册存图 -->
      <v-btn
        v-if="album.can_upload"
        variant="tonal"
        color="primary"
        size="small"
        prepend-icon="mdi-cloud-upload-outline"
        :loading="uploading"
        class="mr-1"
        @click="triggerPick"
      >
        {{ $t('manage.uploadToAlbum') }}
      </v-btn>
      <v-file-input
        ref="fileInput"
        v-model="pickedFiles"
        multiple
        accept="image/*"
        class="d-none"
        @update:model-value="onFilesPicked"
      ></v-file-input>
      <!-- 相册创建者与管理员可以编辑、删除 -->
      <template v-if="canManage">
        <v-btn icon="mdi-cog" variant="text" class="ml-2" @click="openEdit"></v-btn>
        <v-btn
          icon="mdi-delete-outline"
          color="error"
          variant="text"
          class="ml-1"
          :title="$t('manage.deleteAlbum')"
          @click="handleDelete"
        ></v-btn>
      </template>
    </div>
    <p class="mb-6 text-body-1">{{ album.description }}</p>

    <!-- Edit Dialog -->
    <v-dialog v-model="showEditDialog" max-width="500">
      <v-card class="rounded-lg">
        <v-card-title class="pa-4 bg-primary text-white">
          {{ $t('common.edit') }} {{ $t('admin.album') }}
        </v-card-title>
        <v-card-text class="pa-6">
          <v-text-field v-model="editForm.name" :label="$t('admin.name')" variant="outlined" density="comfortable" class="mb-4" @keyup.enter="handleUpdate"></v-text-field>
          <v-textarea v-model="editForm.description" :label="$t('admin.description')" variant="outlined" rows="3" class="mb-4"></v-textarea>
          <v-btn color="primary" block size="large" :loading="saving" :disabled="!editForm.name.trim()" @click="handleUpdate">
            {{ $t('image.update') }}
          </v-btn>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-row>
      <v-col
        v-for="img in images"
        :key="img.id"
        cols="12"
        sm="6"
        md="4"
        lg="3"
      >
        <v-card :to="`/image/${img.id}`">
          <!-- 列表使用缩略图，避免为每张图片加载十几 MB 的原图 -->
          <v-img
            :src="getThumbUrl(img.path)"
            cover
            height="200"
            class="bg-grey-lighten-2"
          >
            <template v-slot:placeholder>
              <div class="d-flex fill-height align-center justify-center">
                <v-progress-circular indeterminate color="grey-lighten-1" size="24" width="2"></v-progress-circular>
              </div>
            </template>
          </v-img>
          <v-card-subtitle class="pt-2 text-truncate">{{ img.original_name }}</v-card-subtitle>
        </v-card>
      </v-col>
    </v-row>

    <!-- 分页：服务端单次最多返回 200 张，图片更多的相册需要翻页才能看全 -->
    <div v-if="totalPages > 1" class="d-flex justify-center mt-6">
      <v-pagination
        v-model="page"
        :length="totalPages"
        :total-visible="7"
        rounded="circle"
      ></v-pagination>
    </div>

    <!-- Global Snackbar for Notifications -->
    <v-snackbar
      v-model="snackbar.show"
      :color="snackbar.color"
      :timeout="3000"
      elevation="24"
      rounded="pill"
    >
      <div class="d-flex align-center">
        <v-icon start class="mr-2">{{ snackbar.icon }}</v-icon>
        {{ snackbar.text }}
      </div>
      <template v-slot:actions>
        <v-btn variant="text" @click="snackbar.show = false">{{ $t('common.close') }}</v-btn>
      </template>
    </v-snackbar>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted, onBeforeUnmount, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/store/user'
import { useI18n } from 'vue-i18n'
import api, { buildThumbUrl } from '@/lib/api'
import { visibilityLabelKey, visibilityChipColor } from '@/lib/album'

const route = useRoute()
const router = useRouter()
const userStore = useUserStore()
const { t } = useI18n()

const album = ref(null)
const images = ref([])
const page = ref(1)
const total = ref(0)
// 每页 48 张（4 列 × 12 行）
const pageSize = 48
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

const showEditDialog = ref(false)
const saving = ref(false)

const isAdmin = computed(() => userStore.user?.role === 'admin')
const canManage = computed(() => (
  !!album.value && (isAdmin.value || Number(album.value.created_by) === Number(userStore.user?.id))
))

const snackbar = reactive({
  show: false,
  text: '',
  color: 'success',
  icon: 'mdi-check-circle'
})

const showNotify = (text, color = 'success') => {
  snackbar.text = text
  snackbar.color = color
  snackbar.icon = color === 'success' ? 'mdi-check-circle' : 'mdi-alert-circle'
  snackbar.show = true
}

const editForm = reactive({
  name: '',
  description: ''
})

const fetchAlbum = async () => {
  try {
    const res = await api.get(`/albums/${route.params.id}`)
    album.value = res.data
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
}

const fetchImages = async () => {
  try {
    const res = await api.get(`/images?albumId=${route.params.id}&pageSize=${pageSize}&page=${page.value}`)
    const data = Array.isArray(res.data) ? { items: res.data, total: res.data.length } : res.data
    images.value = data.items || []
    total.value = data.total || 0
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
}

const openEdit = () => {
  editForm.name = album.value?.name || ''
  editForm.description = album.value?.description || ''
  showEditDialog.value = true
}

const handleUpdate = async () => {
  const name = editForm.name.trim()
  if (!name) {
    showNotify(t('image.nameRequired'), 'error')
    return
  }
  saving.value = true
  try {
    await api.put(`/albums/${route.params.id}`, { name, description: editForm.description })
    showEditDialog.value = false
    showNotify(t('image.updateSuccess'))
    fetchAlbum()
  } catch (e) {
    showNotify(e.response?.data?.error || t('image.updateFailed'), 'error')
  } finally {
    saving.value = false
  }
}

const handleDelete = async () => {
  if (!confirm(t('manage.confirmDeleteAlbum'))) return
  try {
    await api.delete(`/albums/${route.params.id}`)
    showNotify(t('manage.albumDeleted'))
    router.push('/library')
  } catch (e) {
    showNotify(e.response?.data?.error || t('manage.albumDeleteFailed'), 'error')
  }
}

const getThumbUrl = (path) => buildThumbUrl(path)

// 直接上传到当前相册：复用后端 /upload，成功后通过全局事件通知图库与本页刷新
const fileInput = ref(null)
const pickedFiles = ref([])
const uploading = ref(false)

const triggerPick = () => {
  fileInput.value?.$el?.querySelector('input')?.click()
}

const onFilesPicked = async (files) => {
  const list = Array.from(files || []).slice(0, 20) // 后端单次最多 20 个文件
  pickedFiles.value = []
  if (list.length === 0 || !album.value) return
  uploading.value = true
  const formData = new FormData()
  formData.append('albumId', album.value.id)
  list.forEach(file => formData.append('images', file))
  try {
    const res = await api.post('/upload', formData, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 0
    })
    const failures = res.data?.failures || []
    if (failures.length > 0) {
      showNotify(t('home.partialUploadFailed', { count: failures.length }), 'error')
    } else {
      showNotify(t('home.uploadSuccess'))
    }
    window.dispatchEvent(new CustomEvent('hmimg:images-uploaded', {
      detail: { albumId: album.value.id, ids: res.data?.ids || [] }
    }))
  } catch (e) {
    showNotify(e.response?.data?.error || t('home.uploadFailed'), 'error')
  } finally {
    uploading.value = false
  }
}

const handleImagesUploaded = (event) => {
  const uploadedAlbumId = String(event.detail?.albumId || '')
  if (uploadedAlbumId && uploadedAlbumId === String(route.params.id)) {
    page.value = 1
    fetchImages()
  }
}

onMounted(() => {
  fetchAlbum()
  fetchImages()
  window.addEventListener('hmimg:images-uploaded', handleImagesUploaded)
})
onBeforeUnmount(() => {
  window.removeEventListener('hmimg:images-uploaded', handleImagesUploaded)
})
watch(page, fetchImages)
watch(() => route.params.id, () => {
  page.value = 1
  fetchAlbum()
  fetchImages()
})
</script>
