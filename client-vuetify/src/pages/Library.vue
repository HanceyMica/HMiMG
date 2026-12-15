<template>
  <div>
    <div class="d-flex align-center mb-6">
      <v-icon size="32" color="primary" class="mr-3">mdi-image-multiple-outline</v-icon>
      <h1 class="text-h4 font-weight-bold">{{ $t('common.library') }}</h1>
    </div>
    
    <v-tabs v-model="tab" color="primary" class="mb-6 border-b">
      <v-tab value="collections" prepend-icon="mdi-folder-multiple">{{ $t('common.collections') }}</v-tab>
      <v-tab value="albums" prepend-icon="mdi-image-album">{{ $t('common.albums') }}</v-tab>
      <v-tab value="photos" prepend-icon="mdi-image-multiple">{{ $t('common.photos') }}</v-tab>
    </v-tabs>

    <v-window v-model="tab">
      <v-window-item value="collections">
        <v-row>
          <v-col v-for="c in collections" :key="c.id" cols="12" sm="6" md="4" lg="3">
            <v-hover v-slot="{ isHovering, props }">
              <v-card
                v-bind="props"
                :elevation="isHovering ? 8 : 1"
                :to="`/collection/${c.id}`"
                class="rounded-lg transition-swing border"
                flat
              >
                <v-card-item class="bg-surface-variant text-white">
                  <template v-slot:prepend>
                    <v-icon size="32">mdi-folder-outline</v-icon>
                  </template>
                  <v-card-title class="text-subtitle-1">{{ c.name }}</v-card-title>
                </v-card-item>
                <v-card-text class="pa-4 text-body-2 text-grey-darken-1">
                  {{ c.description || $t('common.noDescription') }}
                </v-card-text>
              </v-card>
            </v-hover>
          </v-col>
        </v-row>
      </v-window-item>

      <v-window-item value="albums">
        <v-row>
          <v-col v-for="a in albums" :key="a.id" cols="12" sm="6" md="4" lg="3">
            <v-hover v-slot="{ isHovering, props }">
              <v-card
                v-bind="props"
                :elevation="isHovering ? 8 : 1"
                :to="`/album/${a.id}`"
                class="rounded-lg overflow-hidden transition-swing border"
                flat
              >
                <v-img
                  v-if="a.cover_image"
                  :src="getThumbUrl(a.cover_image)"
                  height="180"
                  cover
                  class="bg-grey-lighten-2"
                >
                  <template v-slot:placeholder>
                    <v-row class="fill-height ma-0" align="center" justify="center">
                      <v-progress-circular indeterminate color="grey-lighten-4"></v-progress-circular>
                    </v-row>
                  </template>
                </v-img>
                <v-sheet v-else height="180" color="grey-lighten-4" class="d-flex align-center justify-center">
                  <v-icon size="48" color="grey-lighten-1">mdi-image-outline</v-icon>
                </v-sheet>
                <!-- 共享 / 公开隐私相册：管理员开放给普通用户上传，列表页加以标识 -->
                <v-card-title class="text-subtitle-1 font-weight-bold">
                  {{ a.name }}
                  <v-chip v-if="a.visibility === 'shared'" size="x-small" color="primary" variant="tonal" class="ml-2">
                    {{ $t('manage.sharedChip') }}
                  </v-chip>
                  <v-chip v-else-if="a.visibility === 'dropbox'" size="x-small" color="secondary" variant="tonal" class="ml-2">
                    {{ $t('manage.dropboxChip') }}
                  </v-chip>
                </v-card-title>
                <v-card-text class="text-caption text-grey text-truncate pt-0">
                  {{ a.description || $t('common.noDescription') }}
                </v-card-text>
              </v-card>
            </v-hover>
          </v-col>
        </v-row>
      </v-window-item>

      <v-window-item value="photos">
        <v-row>
          <v-col
            v-for="img in images"
            :key="img.id"
            cols="12"
            sm="6"
            md="4"
            lg="3"
          >
            <v-hover v-slot="{ isHovering, props }">
              <v-card
                v-bind="props"
                :elevation="isHovering ? 8 : 1"
                :to="`/image/${img.id}`"
                class="rounded-lg overflow-hidden transition-swing border"
                flat
              >
                <v-img
                  :src="getThumbUrl(img.path)"
                  cover
                  height="180"
                  class="bg-grey-lighten-2"
                >
                  <template v-slot:placeholder>
                    <v-row class="fill-height ma-0" align="center" justify="center">
                      <v-progress-circular indeterminate color="grey-lighten-4"></v-progress-circular>
                    </v-row>
                  </template>
                </v-img>
                <v-card-title class="text-subtitle-2 text-truncate pa-3">
                  {{ img.original_name }}
                </v-card-title>
              </v-card>
            </v-hover>
          </v-col>
        </v-row>
        <div class="d-flex justify-center mt-6" v-if="totalPages > 1">
          <v-pagination
            v-model="page"
            :length="totalPages"
            :total-visible="7"
            rounded="circle"
          ></v-pagination>
        </div>
      </v-window-item>
    </v-window>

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
import { ref, reactive, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import api, { buildThumbUrl } from '@/lib/api'

const { t } = useI18n()

const tab = ref('collections')
const albums = ref([])
const collections = ref([])
const images = ref([])
const page = ref(1)
const pageSize = 50
const totalImages = ref(0)
const totalPages = computed(() => Math.max(1, Math.ceil(totalImages.value / pageSize)))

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

const fetchImages = async () => {
  try {
    const imgRes = await api.get('/images', { params: { page: page.value, pageSize } })
    if (Array.isArray(imgRes.data)) {
      images.value = imgRes.data
      totalImages.value = imgRes.data.length
    } else {
      images.value = imgRes.data.items || []
      totalImages.value = imgRes.data.total || 0
    }
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
}

const fetchData = async () => {
  try {
    const [albRes, colRes] = await Promise.all([
      api.get('/albums'),
      api.get('/collections')
    ])
    albums.value = albRes.data
    collections.value = colRes.data
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
  fetchImages()
}

watch(page, fetchImages)

// 列表使用缩略图，避免为每张图片加载十几 MB 的原图
const getThumbUrl = (path) => buildThumbUrl(path)

const handleImagesUploaded = () => {
  fetchData()
}

onMounted(() => {
  fetchData()
  window.addEventListener('hmimg:images-uploaded', handleImagesUploaded)
})
onBeforeUnmount(() => {
  window.removeEventListener('hmimg:images-uploaded', handleImagesUploaded)
})
</script>

<style scoped>
.transition-swing {
  transition: all 0.3s cubic-bezier(0.25, 0.8, 0.25, 1);
}
</style>
