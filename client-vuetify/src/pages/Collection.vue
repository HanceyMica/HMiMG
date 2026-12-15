<template>
  <div v-if="collection">
    <v-breadcrumbs :items="breadcrumbItems" class="px-0 pt-0 pb-2"></v-breadcrumbs>
    <div class="d-flex align-center mb-4 flex-wrap">
      <v-btn icon="mdi-arrow-left" variant="text" @click="$router.back()"></v-btn>
      <h1 class="ml-2">{{ collection.name }}</h1>
      <!-- 合集创建者与管理员可以编辑、删除 -->
      <template v-if="canManage">
        <v-btn icon="mdi-cog" variant="text" class="ml-2" @click="openEdit"></v-btn>
        <v-btn
          icon="mdi-delete-outline"
          color="error"
          variant="text"
          class="ml-1"
          :title="$t('manage.deleteCollection')"
          @click="handleDelete"
        ></v-btn>
      </template>
    </div>
    <p class="mb-6 text-body-1">{{ collection.description }}</p>

    <!-- Edit Dialog -->
    <v-dialog v-model="showEditDialog" max-width="500">
      <v-card class="rounded-lg">
        <v-card-title class="pa-4 bg-primary text-white">
          {{ $t('common.edit') }} {{ $t('admin.collection') }}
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
        v-for="item in collection.children"
        :key="`${item.type}-${item.id}`"
        cols="12"
        sm="6"
        md="4"
        lg="3"
      >
        <v-card class="collection-item" :to="item.type === 'album' ? `/album/${item.id}` : `/collection/${item.id}`">
          <v-img
            v-if="item.cover_image"
            :src="getThumbUrl(item.cover_image)"
            height="150"
            cover
            class="bg-grey-lighten-2"
          >
            <template v-slot:placeholder>
              <div class="d-flex fill-height align-center justify-center">
                <v-progress-circular indeterminate color="grey-lighten-1" size="24" width="2"></v-progress-circular>
              </div>
            </template>
          </v-img>
          <v-sheet v-else height="150" :color="item.type === 'album' ? 'grey-lighten-2' : 'surface-variant'" class="d-flex align-center justify-center">
            <v-icon size="48" color="grey">{{ item.type === 'album' ? 'mdi-image' : 'mdi-folder' }}</v-icon>
          </v-sheet>
          <v-card-title class="text-truncate">
             <v-icon v-if="item.type === 'collection'" start size="small">mdi-folder-outline</v-icon>
             {{ item.name }}
          </v-card-title>
          <!-- 从合集移除：只解除归属关系，不删除条目本身 -->
          <v-btn
            v-if="canManage"
            icon="mdi-close"
            size="small"
            variant="flat"
            color="surface"
            class="remove-btn"
            :title="$t('manage.removeFromCollection')"
            @click.prevent.stop="handleRemove(item)"
          ></v-btn>
        </v-card>
      </v-col>
    </v-row>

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
import { ref, reactive, onMounted, watch, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/store/user'
import { useI18n } from 'vue-i18n'
import api, { buildThumbUrl } from '@/lib/api'

const route = useRoute()
const router = useRouter()
const userStore = useUserStore()
const { t } = useI18n()

const collection = ref(null)
// 祖先链（根 → 父），由 GET /collections/:id/path 返回；用于面包屑导航
const ancestors = ref([])
const showEditDialog = ref(false)
const saving = ref(false)

// 面包屑：图库 › 顶层合集 › … › 父合集 › 当前合集（当前项不可点击）
const breadcrumbItems = computed(() => {
  const items = [{ title: t('common.library'), to: '/library', disabled: false }]
  for (const a of ancestors.value) {
    items.push({ title: a.name, to: `/collection/${a.id}`, disabled: false })
  }
  if (collection.value) items.push({ title: collection.value.name, disabled: true })
  return items
})

const isAdmin = computed(() => userStore.user?.role === 'admin')
const canManage = computed(() => (
  !!collection.value && (isAdmin.value || Number(collection.value.created_by) === Number(userStore.user?.id))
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

const fetchData = async () => {
  try {
    const res = await api.get(`/collections/${route.params.id}`)
    collection.value = res.data
    // 祖先链单独请求：失败时仅不显示面包屑，不影响合集内容
    ancestors.value = (await api.get(`/collections/${route.params.id}/path`)).data || []
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
}

const openEdit = () => {
  editForm.name = collection.value?.name || ''
  editForm.description = collection.value?.description || ''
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
    await api.put(`/collections/${route.params.id}`, { name, description: editForm.description })
    showEditDialog.value = false
    showNotify(t('image.updateSuccess'))
    fetchData()
  } catch (e) {
    showNotify(e.response?.data?.error || t('image.updateFailed'), 'error')
  } finally {
    saving.value = false
  }
}

const handleDelete = async () => {
  if (!confirm(t('manage.confirmDeleteCollection'))) return
  try {
    await api.delete(`/collections/${route.params.id}`)
    showNotify(t('manage.collectionDeleted'))
    router.push('/library')
  } catch (e) {
    showNotify(e.response?.data?.error || t('manage.collectionDeleteFailed'), 'error')
  }
}

const handleRemove = async (item) => {
  if (!confirm(t('manage.removeConfirm'))) return
  try {
    await api.delete(`/collections/${route.params.id}/items/${item.type}/${item.id}`)
    showNotify(t('manage.removeSuccess'))
    fetchData()
  } catch (e) {
    showNotify(e.response?.data?.error || t('manage.removeFailed'), 'error')
  }
}

const getThumbUrl = (path) => buildThumbUrl(path)

onMounted(fetchData)
watch(() => route.params.id, fetchData)
</script>

<style scoped>
/* v-card 默认 position: relative，移除按钮固定在卡片右上角 */
.remove-btn {
  position: absolute;
  top: 4px;
  right: 4px;
  z-index: 1;
}
</style>
