<template>
  <div class="text-center">
    <div class="hero-section py-8 py-sm-16">
      <p class="text-h4 text-sm-h3 font-weight-bold mb-4 mt-4 mt-sm-8">
        {{ $t('home.welcome', { title: settingsStore.websiteTitle }) }}
      </p>
      <v-row justify="center">
        <v-col cols="12" md="8" lg="6">
          <v-hover v-slot="{ isHovering, props }">
            <v-card
              v-bind="props"
              :elevation="isHovering ? 8 : 2"
              :class="['pa-8', 'mb-12', 'border-dashed', 'rounded-xl', 'cursor-pointer', 'upload-card', isDragging ? 'drag-active' : '']"
              @click="triggerFileInput"
              @dragover.prevent="isDragging = true"
              @dragleave.prevent="isDragging = false"
              @drop.prevent="onDrop"
            >
              <v-icon size="64" color="primary" class="mb-4">mdi-cloud-upload-outline</v-icon>
              <div class="text-h6 mb-2 upload-text">{{ $t('home.dragDropText') }}</div>
              <div class="text-body-2 text-grey-darken-1">{{ $t('home.dragDropHint') }}</div>
              
              <v-file-input
                ref="fileInput"
                v-model="files"
                multiple
                class="d-none"
                @update:model-value="onFilesSelected"
              ></v-file-input>
            </v-card>
          </v-hover>
        </v-col>
      </v-row>

      <div class="d-flex justify-center gap-4">
        <v-btn
          to="/library"
          color="primary"
          size="large"
          prepend-icon="mdi-image-multiple"
          class="text-none px-8 rounded-pill"
        >
          {{ $t('common.library') }}
        </v-btn>
        <v-btn
          v-if="isAdmin"
          to="/admin"
          variant="outlined"
          size="large"
          prepend-icon="mdi-cog"
          class="text-none px-8 rounded-pill"
        >
          {{ $t('common.admin') }}
        </v-btn>
      </div>
    </div>

    <!-- Upload Modal -->
    <v-dialog v-model="showUploadModal" max-width="500">
      <v-card class="rounded-lg">
        <v-card-title class="pa-4 bg-primary text-white">
          {{ $t('home.selectAlbumToUpload') }}
        </v-card-title>
        <v-card-text class="pa-6">
          <div class="mb-4">{{ $t('home.filesSelected', { count: files.length }) }}</div>
          <div v-if="albums.length === 0" class="text-body-2 text-medium-emphasis mb-4">{{ $t('home.noUploadableAlbum') }}</div>
          <v-select
            v-model="uploadForm.albumId"
            :items="albumOptions"
            item-title="name"
            item-value="id"
            :label="$t('home.selectAlbum')"
            variant="outlined"
            density="comfortable"
            class="mb-4"
          ></v-select>
          <v-progress-linear
            v-if="uploading"
            :model-value="uploadProgress"
            color="primary"
            height="8"
            rounded
            class="mb-4"
          ></v-progress-linear>
          <v-btn
            color="primary"
            block
            size="large"
            :loading="uploading"
            :disabled="!uploadForm.albumId"
            @click="handleUpload"
          >
            {{ $t('home.upload') }}
          </v-btn>
        </v-card-text>
      </v-card>
    </v-dialog>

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
import { ref, reactive, onMounted, computed } from 'vue'
import { useRouter } from 'vue-router'
import api from '@/lib/api'
import { visibilityLabelKey } from '@/lib/album'
import { useUserStore } from '@/store/user'
import { useSettingsStore } from '@/store/settings'
import { useI18n } from 'vue-i18n'

const router = useRouter()
const userStore = useUserStore()
const settingsStore = useSettingsStore()
const { t } = useI18n()
const isAdmin = computed(() => userStore.user?.role === 'admin')

const albums = ref([])
const files = ref([])
const uploading = ref(false)
const uploadProgress = ref(0)
const isDragging = ref(false)
const showUploadModal = ref(false)
const fileInput = ref(null)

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

const uploadForm = reactive({
  albumId: null
})

const fetchData = async () => {
  try {
    const res = await api.get('/albums')
    // 只列出当前用户有权上传的相册：自己创建的，或管理员设为共享 / 公开隐私的
    albums.value = (res.data || []).filter(a => a.can_upload !== false)
    // Ensure settings are fetched
    if (settingsStore.websiteTitle === 'HMiMG') {
      await settingsStore.fetchPublicSettings()
    }
  } catch (e) {
    console.error(e)
  }
}

// 下拉项附带可见性说明，让用户存入前就知道谁能看到这张图片
const albumOptions = computed(() => albums.value.map(a => ({
  id: a.id,
  name: a.name,
  props: { subtitle: t(visibilityLabelKey(a.visibility)) }
})))

const triggerFileInput = () => {
  const input = document.querySelector('.v-file-input input')
  if (input) input.click()
}

const onFilesSelected = (selectedFiles) => {
  if (selectedFiles && selectedFiles.length > 0) {
    showUploadModal.value = true
  }
}

const onDrop = (e) => {
  isDragging.value = false
  const dropped = Array.from(e.dataTransfer?.files || []).filter(
    (f) => f.type && f.type.startsWith('image/')
  )
  if (dropped.length === 0) return
  files.value = [...files.value, ...dropped]
  showUploadModal.value = true
}

const handleUpload = async () => {
  if (files.value.length === 0) return
  uploading.value = true
  uploadProgress.value = 0
  const formData = new FormData()
  formData.append('albumId', uploadForm.albumId)
  files.value.forEach(file => {
    formData.append('images', file)
  })

  try {
    const res = await api.post('/upload', formData, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 0,
      onUploadProgress: (e) => {
        if (e.total) {
          uploadProgress.value = Math.round((e.loaded / e.total) * 100)
        }
      }
    })
    const albumId = uploadForm.albumId
    const failures = res.data?.failures || []
    files.value = []
    uploadForm.albumId = null
    showUploadModal.value = false
    window.dispatchEvent(new CustomEvent('hmimg:images-uploaded', {
      detail: {
        albumId,
        ids: res.data?.ids || []
      }
    }))
    if (failures.length > 0) {
      showNotify(t('home.partialUploadFailed', { count: failures.length }), 'error')
    } else {
      showNotify(t('home.uploadSuccess'))
    }
    fetchData()
    if (albumId) {
      router.push(`/album/${albumId}`)
    }
  } catch (e) {
    const failures = e.response?.data?.failures
    if (Array.isArray(failures) && failures.length > 0) {
      showNotify(t('home.partialUploadFailed', { count: failures.length }), 'error')
    } else {
      showNotify(t('home.uploadFailed'), 'error')
    }
  } finally {
    uploading.value = false
    uploadProgress.value = 0
  }
}

onMounted(fetchData)
</script>

<style scoped>
.border-dashed {
  border: 2px dashed rgba(var(--v-border-color), 0.3) !important;
}

.upload-card {
  transition: all 0.3s ease;
}

.drag-active {
  border-color: rgb(var(--v-theme-primary)) !important;
  background-color: rgba(var(--v-theme-primary), 0.05) !important;
}

.v-theme--dark .upload-text {
  color: rgba(255, 255, 255, 0.9) !important;
}

.v-theme--light .upload-text {
  color: rgba(0, 0, 0, 0.87) !important;
}

.gap-4 {
  gap: 16px;
}
.transition-swing {
  transition: all 0.3s cubic-bezier(0.25, 0.8, 0.25, 1);
}
</style>
