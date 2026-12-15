<template>
  <div class="admin-page">
    <div class="d-flex align-center mb-8">
      <v-icon size="40" color="primary" class="mr-4">mdi-shield-check-outline</v-icon>
      <h1 class="text-h4 font-weight-bold">{{ $t('admin.dashboard') }}</h1>
    </div>
    
    <v-tabs v-model="activeTab" color="primary" class="mb-6 border-b">
      <v-tab value="system" prepend-icon="mdi-tune">{{ $t('admin.systemSettings') }}</v-tab>
      <v-tab value="organize" prepend-icon="mdi-folder-cog">{{ $t('admin.organize') }}</v-tab>
      <v-tab value="users" prepend-icon="mdi-account-group">{{ $t('admin.users') }}</v-tab>
      <v-tab value="account" prepend-icon="mdi-account-cog">{{ $t('admin.accountSettings') }}</v-tab>
    </v-tabs>

    <v-window v-model="activeTab">
      <!-- System Settings -->
      <v-window-item value="system">
        <v-card border flat class="pa-6 rounded-lg">
          <v-form @submit.prevent="handleUpdateSettings">
            <v-row>
              <v-col cols="12" md="6">
                <v-text-field
                  v-model="settings.website_title"
                  :label="$t('admin.websiteTitle')"
                  variant="outlined"
                  density="comfortable"
                  prepend-inner-icon="mdi-format-title"
                ></v-text-field>
              </v-col>
              <v-col cols="12" md="6">
                <v-text-field
                  v-model="settings.max_users"
                  :label="$t('admin.maxUsers')"
                  type="number"
                  variant="outlined"
                  density="comfortable"
                  prepend-inner-icon="mdi-account-group"
                ></v-text-field>
              </v-col>
              <v-col cols="12" md="6">
                <v-select
                  v-model="settings.default_language"
                  :items="languages"
                  item-title="label"
                  item-value="value"
                  :label="$t('admin.defaultLanguage')"
                  variant="outlined"
                  density="comfortable"
                  prepend-inner-icon="mdi-translate"
                ></v-select>
              </v-col>
              <v-col cols="12">
                <v-switch
                  v-model="settings.allow_registration"
                  :label="$t('admin.allowRegistration')"
                  color="primary"
                  inset
                  hide-details
                ></v-switch>
              </v-col>
            </v-row>
            <v-btn type="submit" color="primary" class="mt-6 px-8" size="large" :loading="savingSettings">
              {{ $t('admin.saveSettings') }}
            </v-btn>
          </v-form>
        </v-card>
      </v-window-item>

      <!-- Organize (Albums/Collections)：左侧结构树 + 右侧详情面板 -->
      <v-window-item value="organize">
        <v-row>
          <!-- 左侧：合集与相册的层级树，未归档相册单独成组 -->
          <v-col cols="12" md="5" lg="4">
            <v-card border flat class="rounded-lg organize-tree-card">
              <div class="d-flex align-center pa-4 pb-2">
                <div class="text-h6 font-weight-bold">{{ $t('admin.structureTitle') }}</div>
                <v-spacer></v-spacer>
                <v-menu>
                  <template v-slot:activator="{ props }">
                    <v-btn color="primary" variant="tonal" size="small" prepend-icon="mdi-plus" v-bind="props">
                      {{ $t('admin.newBtn') }}
                    </v-btn>
                  </template>
                  <v-list density="compact">
                    <v-list-item @click="openCreateDialog('album')">
                      <v-list-item-title><v-icon size="small" class="mr-2">mdi-image-plus</v-icon>{{ $t('admin.createAlbum') }}</v-list-item-title>
                    </v-list-item>
                    <v-list-item @click="openCreateDialog('collection')">
                      <v-list-item-title><v-icon size="small" class="mr-2">mdi-folder-plus</v-icon>{{ $t('admin.createCollection') }}</v-list-item-title>
                    </v-list-item>
                  </v-list>
                </v-menu>
              </div>
              <v-divider></v-divider>
              <div v-if="!treeLoading && treeItems.length === 0" class="pa-6 text-body-2 text-medium-emphasis">
                {{ $t('admin.emptyTree') }}
              </div>
              <v-treeview
                v-else
                v-model:opened="openedNodes"
                :items="treeItems"
                :loading="treeLoading"
                item-value="id"
                item-title="title"
                item-props="props"
                select-strategy="single"
                return-object
                class="organize-tree"
                @update:selected="onSelectNode"
              >
                <template v-slot:prepend="{ item }">
                  <v-icon size="small" :color="item.props?.color">{{ item.props?.icon }}</v-icon>
                </template>
                <template v-slot:title="{ item }">
                  <span :class="{ 'text-medium-emphasis': item.props?.muted }">{{ item.title }}</span>
                  <v-chip v-if="item.props?.chip" size="x-small" variant="tonal" :color="item.props.chipColor" class="ml-2">
                    {{ item.props.chip }}
                  </v-chip>
                </template>
              </v-treeview>
            </v-card>
          </v-col>

          <!-- 右侧：选中节点的详情，名称/描述/访问权限/所属合集/删除都在这里 -->
          <v-col cols="12" md="7" lg="8">
            <v-card border flat class="pa-6 rounded-lg" min-height="320">
              <div v-if="!selectedNode" class="text-body-2 text-medium-emphasis text-center py-16">
                {{ $t('admin.selectNodeHint') }}
              </div>

              <div v-else-if="selectedNode.type === 'unarchived'" class="text-body-2 text-medium-emphasis py-8">
                {{ $t('admin.unarchivedHint') }}
              </div>

              <template v-else>
                <div class="d-flex align-center flex-wrap gap-2 mb-2">
                  <v-icon :color="selectedNode.type === 'album' ? 'primary' : 'secondary'">
                    {{ selectedNode.type === 'album' ? 'mdi-image-album' : 'mdi-folder-outline' }}
                  </v-icon>
                  <v-chip v-if="selectedNode.type === 'album'" size="small" variant="tonal" :color="visibilityChipColor(selectedNode.raw.visibility)">
                    {{ visibilityLabel(selectedNode.raw.visibility) }}
                  </v-chip>
                  <v-spacer></v-spacer>
                  <span v-if="selectedNode.type === 'album'" class="text-caption text-medium-emphasis">
                    {{ $t('admin.owner') }}: {{ ownerName(selectedNode.raw) }}
                  </span>
                  <v-btn
                    icon="mdi-delete-outline"
                    color="error"
                    variant="text"
                    size="small"
                    :title="selectedNode.type === 'album' ? $t('manage.deleteAlbum') : $t('manage.deleteCollection')"
                    @click="selectedNode.type === 'album' ? handleDeleteAlbum(selectedNode) : handleDeleteCollection(selectedNode)"
                  ></v-btn>
                </div>

                <v-text-field v-model="detailForm.name" :label="$t('admin.name')" variant="outlined" density="comfortable" class="mb-2" hide-details></v-text-field>
                <v-textarea v-model="detailForm.description" :label="$t('admin.description')" variant="outlined" rows="2" auto-grow class="mb-2" hide-details></v-textarea>
                <div class="d-flex align-center mb-4">
                  <v-btn color="primary" variant="text" size="small" prepend-icon="mdi-content-save-outline" :disabled="!detailDirty" :loading="savingDetail" @click="handleSaveDetail">
                    {{ $t('admin.save') }}
                  </v-btn>
                  <v-spacer></v-spacer>
                  <span class="text-caption text-medium-emphasis">
                    {{ selectedNode.type === 'album'
                      ? $t('admin.imageCount', { count: selectedNode.imageCount ?? '…' })
                      : $t('admin.childCount', { count: selectedNode.children.length }) }}
                  </span>
                </div>

                <!-- 访问权限只对相册有意义 -->
                <template v-if="selectedNode.type === 'album'">
                  <v-divider class="mb-4"></v-divider>
                  <v-select
                    :model-value="selectedNode.raw.visibility || 'private'"
                    :items="visibilityOptions"
                    :label="$t('admin.visibility')"
                    :hint="$t('admin.visibilityHint')"
                    persistent-hint
                    variant="outlined"
                    density="comfortable"
                    class="mb-2"
                    @update:model-value="handleUpdateVisibility(selectedNode.raw, $event)"
                  ></v-select>

                  <!-- 公开隐私相册：逐个指定可以上传的普通用户 -->
                  <template v-if="selectedNode.raw.visibility === 'dropbox'">
                    <div class="text-subtitle-2 font-weight-medium mt-4 mb-2">{{ $t('admin.grantsTitle') }}</div>
                    <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('admin.grantsHint') }}</div>
                    <div v-if="grantsLoading" class="text-body-2 mb-3">{{ $t('admin.grantsLoading') }}</div>
                    <template v-else>
                      <div v-if="grants.length" class="d-flex flex-wrap gap-2 mb-3">
                        <v-chip
                          v-for="g in grants"
                          :key="g.user_id"
                          size="small"
                          closable
                          :disabled="revoking === g.user_id"
                          @click:close="handleRemoveGrant(selectedNode.raw, g)"
                        >
                          {{ g.username }}
                        </v-chip>
                      </div>
                      <div v-else class="text-body-2 text-disabled mb-3">{{ $t('admin.grantsEmpty') }}</div>
                      <v-row dense align="center">
                        <v-col cols="12" sm="8">
                          <v-select
                            v-model="grantUserId"
                            :items="grantableUsers"
                            item-title="username"
                            item-value="id"
                            :label="$t('admin.grantAdd')"
                            :no-data-text="$t('admin.grantsNoCandidates')"
                            variant="outlined"
                            density="comfortable"
                            hide-details
                          ></v-select>
                        </v-col>
                        <v-col cols="12" sm="4">
                          <v-btn block variant="outlined" :disabled="!grantUserId" :loading="granting" @click="handleAddGrant(selectedNode.raw)">
                            {{ $t('admin.grant') }}
                          </v-btn>
                        </v-col>
                      </v-row>
                    </template>
                  </template>
                </template>

                <v-divider class="my-4"></v-divider>
                <div class="text-subtitle-2 font-weight-medium mb-2">{{ $t('admin.parentCollection') }}</div>
                <v-row dense align="center">
                  <v-col cols="12" sm="8">
                    <v-select
                      v-model="moveTarget"
                      :items="moveTargetOptions"
                      item-title="title"
                      item-value="value"
                      variant="outlined"
                      density="comfortable"
                      hide-details
                    ></v-select>
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-btn block variant="outlined" :disabled="!moveTargetChanged" :loading="moving" @click="handleMove(selectedNode)">
                      {{ $t('admin.move') }}
                    </v-btn>
                  </v-col>
                </v-row>
              </template>
            </v-card>
          </v-col>
        </v-row>

        <!-- 新建相册 / 合集：可顺带加入当前选中的合集 -->
        <v-dialog v-model="createDialog.show" max-width="480">
          <v-card class="rounded-lg">
            <v-card-title class="pa-4 text-white" :class="createDialog.type === 'album' ? 'bg-primary' : 'bg-secondary'">
              {{ createDialog.type === 'album' ? $t('admin.createAlbum') : $t('admin.createCollection') }}
            </v-card-title>
            <v-card-text class="pa-6">
              <v-text-field v-model="createDialog.name" :label="$t('admin.name')" variant="outlined" density="comfortable" class="mb-4" @keyup.enter="handleCreate"></v-text-field>
              <v-textarea v-model="createDialog.description" :label="$t('admin.description')" variant="outlined" rows="3" class="mb-2"></v-textarea>
              <v-checkbox
                v-if="createDialog.parent"
                v-model="createDialog.addToParent"
                density="compact"
                hide-details
                :label="$t('admin.createAndAdd', { name: createDialog.parent.name })"
              ></v-checkbox>
              <v-btn color="primary" block size="large" class="mt-4" :loading="creating" :disabled="!createDialog.name.trim()" @click="handleCreate">
                {{ $t('admin.create') }}
              </v-btn>
            </v-card-text>
          </v-card>
        </v-dialog>
      </v-window-item>

      <!-- Users Management -->
      <v-window-item value="users">
        <v-card border flat class="rounded-lg">
          <v-data-table
            :headers="userTableHeaders"
            :items="users"
            :loading="loadingUsers"
            class="rounded-lg"
          >
            <template v-slot:item.role="{ item }">
              <v-chip
                size="small"
                :color="item.role === 'admin' ? 'primary' : 'default'"
                variant="tonal"
              >
                {{ item.role === 'admin' ? $t('admin.roleAdmin') : $t('admin.roleUser') }}
              </v-chip>
            </template>
            <template v-slot:item.actions="{ item }">
              <div class="d-flex ga-2">
                <v-btn
                  size="small"
                  variant="outlined"
                  :disabled="item.id === userStore.user?.id"
                  @click="handleToggleRole(item)"
                >
                  {{ item.role === 'admin' ? $t('admin.roleUser') : $t('admin.roleAdmin') }}
                </v-btn>
                <v-btn
                  size="small"
                  color="error"
                  variant="outlined"
                  :disabled="item.id === userStore.user?.id"
                  @click="handleDeleteUser(item)"
                >
                  {{ $t('admin.deleteUser') }}
                </v-btn>
              </div>
            </template>
          </v-data-table>
        </v-card>
      </v-window-item>

      <!-- Account Settings -->
      <v-window-item value="account">
        <ProfileForm @notify="showNotify" />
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
import { ref, reactive, computed, onMounted } from 'vue'
import api from '@/lib/api'
import { visibilityLabelKey, visibilityChipKey, visibilityChipColor } from '@/lib/album'
import { useUserStore } from '@/store/user'
import { useSettingsStore } from '@/store/settings'
import ProfileForm from '@/components/ProfileForm.vue'
import { useI18n } from 'vue-i18n'

const userStore = useUserStore()
const settingsStore = useSettingsStore()
const { t } = useI18n()

const activeTab = ref('system')
const savingSettings = ref(false)
const albums = ref([])
const collections = ref([])
const languages = [
  { label: 'English', value: 'en' },
  { label: '简体中文', value: 'zh' },
  { label: '日本語', value: 'ja' }
]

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

const settings = reactive({
  website_title: '',
  max_users: 100,
  allow_registration: true,
  default_language: 'zh'
})

// ---------- 相册 / 合集结构树 ----------
// 节点统一形如 { id: 'album-3' | 'collection-5' | 'unarchived', type, title, raw, children, props }
const treeItems = ref([])
const openedNodes = ref([])
const treeLoading = ref(false)
const selectedNode = ref(null)
const detailForm = reactive({ name: '', description: '' })
const savingDetail = ref(false)
const moving = ref(false)
const moveTarget = ref(0) // 目标父合集 ID，0 表示不放入任何合集
const createDialog = reactive({ show: false, type: 'album', name: '', description: '', parent: null, addToParent: true })
const creating = ref(false)

// 非响应式的索引：子节点 -> 父合集 ID、合集 ID -> 详情（含子项类型，用于判断能否接收相册/合集）
let parentOfKey = new Map()
let collectionDetail = new Map()
let pendingSelectKey = ''

const nodeKey = (type, id) => `${type}-${id}`

const users = ref([])
const loadingUsers = ref(false)
const userTableHeaders = computed(() => [
  { title: t('admin.username'), key: 'username' },
  { title: t('admin.email'), key: 'email' },
  { title: t('admin.phone'), key: 'phone' },
  { title: t('admin.role'), key: 'role' },
  { title: t('admin.createdAt'), key: 'created_at' },
  { title: t('admin.actions'), key: 'actions', sortable: false }
])

const fetchUsers = async () => {
  loadingUsers.value = true
  try {
    const res = await api.get('/admin/users')
    users.value = res.data
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  } finally {
    loadingUsers.value = false
  }
}

const handleToggleRole = async (user) => {
  const newRole = user.role === 'admin' ? 'user' : 'admin'
  try {
    await api.put(`/admin/users/${user.id}/role`, { role: newRole })
    showNotify(t('admin.roleUpdated'))
    fetchUsers()
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.roleUpdateFailed'), 'error')
  }
}

const handleDeleteUser = async (user) => {
  if (!confirm(t('admin.confirmDeleteUser'))) return
  try {
    await api.delete(`/admin/users/${user.id}`)
    showNotify(t('admin.userDeleted'))
    fetchUsers()
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.userDeleteFailed'), 'error')
  }
}

const fetchSettings = async () => {
  try {
    const settRes = await api.get('/settings')
    Object.assign(settings, {
      ...settRes.data,
      max_users: Number(settRes.data.max_users),
      allow_registration: settRes.data.allow_registration === 'true'
    })
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  }
}

onMounted(() => {
  fetchSettings()
  loadTree()
  fetchUsers()
})

const handleUpdateSettings = async () => {
  savingSettings.value = true
  try {
    // 按接口约定的类型提交：数值、布尔值不经过字符串转换
    await api.put('/settings', {
      website_title: settings.website_title,
      max_users: Number(settings.max_users),
      allow_registration: Boolean(settings.allow_registration),
      default_language: settings.default_language
    })
    await settingsStore.fetchPublicSettings()
    showNotify(t('admin.settingsUpdated'))
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.settingsFailed'), 'error')
  } finally {
    savingSettings.value = false
  }
}

// 树节点上的可见性小标签（共享 / 公开隐私）
const visibilityChip = (visibility) => {
  const key = visibilityChipKey(visibility)
  return key ? { chip: t(key), chipColor: visibilityChipColor(visibility) } : {}
}

const albumNode = (album) => ({
  id: nodeKey('album', album.id),
  type: 'album',
  title: album.name,
  raw: album,
  imageCount: null,
  props: { icon: 'mdi-image-outline', color: 'grey-darken-1', ...visibilityChip(album.visibility) }
})

// loadTree 拉取相册与全部合集详情，重建层级树；重建后保持之前的选中节点
const loadTree = async () => {
  treeLoading.value = true
  try {
    const [albRes, colRes] = await Promise.all([api.get('/albums'), api.get('/collections')])
    albums.value = albRes.data || []
    collections.value = colRes.data || []

    // 合集数量通常很少，逐个取详情拿子项即可
    const details = await Promise.all(collections.value.map(c =>
      api.get(`/collections/${c.id}`).then(r => r.data).catch(() => null)
    ))
    collectionDetail = new Map()
    parentOfKey = new Map()
    const archivedAlbums = new Set()
    for (const d of details) {
      if (!d) continue
      collectionDetail.set(d.id, d)
      for (const child of d.children || []) {
        parentOfKey.set(nodeKey(child.type, child.id), d.id)
        if (child.type === 'album') archivedAlbums.add(child.id)
      }
    }

    const buildCollectionNode = (col, stack) => {
      const children = []
      for (const child of collectionDetail.get(col.id)?.children || []) {
        if (child.type === 'album') {
          children.push(albumNode(child))
        } else if (!stack.has(child.id)) {
          // 后端已阻止循环嵌套，stack 仅作兜底防止无限递归
          children.push(buildCollectionNode(child, new Set([...stack, child.id])))
        }
      }
      return { id: nodeKey('collection', col.id), type: 'collection', title: col.name, raw: col, children,
        props: { icon: 'mdi-folder-outline', color: 'secondary' } }
    }

    const roots = collections.value
      .filter(c => !parentOfKey.has(nodeKey('collection', c.id)))
      .map(c => buildCollectionNode(c, new Set([c.id])))

    // 不在任何合集里的相册单独成组，避免"建了却找不到"
    const loose = albums.value.filter(a => !archivedAlbums.has(a.id))
    if (loose.length) {
      roots.push({
        id: 'unarchived', type: 'unarchived', title: t('admin.unarchived'),
        children: loose.map(albumNode),
        props: { icon: 'mdi-folder-open-outline', color: 'grey', muted: true }
      })
    }
    treeItems.value = roots
    // 首次进入时展开全部顶层节点，否则"未归档相册"等分组会被折叠而看不到
    if (openedNodes.value.length === 0) {
      openedNodes.value = roots.map(r => r.id)
    }
    // 保持选中节点的祖先展开，并恢复选中
    if (selectedNode.value) {
      const ancestors = []
      let key = selectedNode.value.id
      while (parentOfKey.has(key)) {
        const pid = parentOfKey.get(key)
        ancestors.push(nodeKey('collection', pid))
        key = nodeKey('collection', pid)
      }
      openedNodes.value = [...new Set([...openedNodes.value, ...ancestors])]
    }
    const keyToSelect = pendingSelectKey || selectedNode.value?.id
    pendingSelectKey = ''
    if (keyToSelect) selectNodeByKey(keyToSelect)
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  } finally {
    treeLoading.value = false
  }
}

const findNode = (nodes, key) => {
  for (const n of nodes) {
    if (n.id === key) return n
    const hit = findNode(n.children || [], key)
    if (hit) return hit
  }
  return null
}

// 选中节点后填充详情表单与"所属合集"下拉
const selectNodeByKey = (key) => {
  const node = findNode(treeItems.value, key)
  selectedNode.value = node
  if (!node || node.type === 'unarchived') return
  detailForm.name = node.raw.name || ''
  detailForm.description = node.raw.description || ''
  moveTarget.value = parentOfKey.get(node.id) || 0
  if (node.type === 'album' && node.imageCount === null) {
    api.get('/images', { params: { albumId: node.raw.id, pageSize: 1 } })
      .then(res => { node.imageCount = res.data?.total ?? 0 })
      .catch(() => { node.imageCount = 0 })
  }
  // 公开隐私相册才需要拉取授权列表，其他类型直接清空
  loadGrants(node.type === 'album' && node.raw.visibility === 'dropbox' ? node.raw.id : null)
}

// v-treeview 单选策略下 selected 可能是单值或数组，统一处理
const onSelectNode = (selected) => {
  const node = Array.isArray(selected) ? selected[0] : selected
  if (node) selectNodeByKey(node.id)
}

const detailDirty = computed(() => !!selectedNode.value && selectedNode.value.type !== 'unarchived' && (
  detailForm.name.trim() !== (selectedNode.value.raw.name || '') ||
  detailForm.description !== (selectedNode.value.raw.description || '')
))

const handleSaveDetail = async () => {
  const node = selectedNode.value
  if (!node || !detailForm.name.trim()) return
  savingDetail.value = true
  try {
    const url = node.type === 'album' ? `/albums/${node.raw.id}` : `/collections/${node.raw.id}`
    await api.put(url, { name: detailForm.name.trim(), description: detailForm.description })
    node.raw.name = detailForm.name.trim()
    node.raw.description = detailForm.description
    node.title = node.raw.name
    showNotify(t('image.updateSuccess'))
  } catch (e) {
    showNotify(e.response?.data?.error || t('image.updateFailed'), 'error')
  } finally {
    savingDetail.value = false
  }
}

// 收集某个合集节点下所有后代合集的 ID，用于禁止把合集移入自己的后代
const descendantIds = (node, out = new Set()) => {
  for (const child of node.children || []) {
    if (child.type === 'collection') { out.add(child.raw.id); descendantIds(child, out) }
  }
  return out
}

// 目标合集列表：非法目标置灰并说明原因，而不是直接隐藏，让管理员知道"为什么不能放"
// 不合法的两种情况：自身或其后代（循环嵌套）、已装了另一类型子项的合集（后端禁止混装）
const moveTargetOptions = computed(() => {
  const node = selectedNode.value
  if (!node || node.type === 'unarchived') return []
  const type = node.type
  const forbidden = type === 'collection' ? new Set([node.raw.id, ...descendantIds(node)]) : new Set()
  const options = [{ title: t('admin.noCollection'), value: 0 }]
  const walk = (nodes, path) => {
    for (const n of nodes) {
      if (n.type !== 'collection') continue
      const children = collectionDetail.get(n.raw.id)?.children || []
      let reason = ''
      if (forbidden.has(n.raw.id)) reason = t('admin.targetSelf')
      else if (!children.every(c => c.type === type)) {
        reason = type === 'album' ? t('admin.targetHasCollections') : t('admin.targetHasAlbums')
      }
      options.push({
        title: [...path, n.title].join(' / '),
        value: n.raw.id,
        props: reason ? { subtitle: reason, disabled: true } : {}
      })
      walk(n.children || [], [...path, n.title])
    }
  }
  walk(treeItems.value, [])
  return options
})

const moveTargetChanged = computed(() => !!selectedNode.value && selectedNode.value.type !== 'unarchived' &&
  moveTarget.value !== (parentOfKey.get(selectedNode.value.id) || 0))

// 移动 = 从旧合集移除 + 加入新合集；两步分别提交，后端会校验归属与循环嵌套
const handleMove = async (node) => {
  const oldParent = parentOfKey.get(node.id) || 0
  if (oldParent === moveTarget.value) return
  moving.value = true
  try {
    if (oldParent) await api.delete(`/collections/${oldParent}/items/${node.type}/${node.raw.id}`)
    if (moveTarget.value) {
      await api.post('/collections/add', { collectionId: moveTarget.value, itemType: node.type, itemId: node.raw.id })
    }
    showNotify(t('admin.moved'))
    await loadTree()
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.moveFailed'), 'error')
    await loadTree()
  } finally {
    moving.value = false
  }
}

const handleDeleteAlbum = async (node) => {
  const count = node.imageCount ?? 0
  const msg = count > 0 ? t('admin.deleteConfirmCount', { count }) : t('manage.confirmDeleteAlbum')
  if (!confirm(msg)) return
  try {
    await api.delete(`/albums/${node.raw.id}`)
    selectedNode.value = null
    showNotify(t('manage.albumDeleted'))
    await loadTree()
  } catch (e) {
    showNotify(e.response?.data?.error || t('manage.albumDeleteFailed'), 'error')
  }
}

const handleDeleteCollection = async (node) => {
  if (!confirm(t('manage.confirmDeleteCollection'))) return
  try {
    await api.delete(`/collections/${node.raw.id}`)
    selectedNode.value = null
    showNotify(t('manage.collectionDeleted'))
    await loadTree()
  } catch (e) {
    showNotify(e.response?.data?.error || t('manage.collectionDeleteFailed'), 'error')
  }
}

// 新建时若正选中某个合集，默认顺带加入它
const openCreateDialog = (type) => {
  const current = selectedNode.value
  let parent = null
  if (current?.type === 'collection') parent = current.raw
  else if (current?.type === 'album') {
    const pid = parentOfKey.get(current.id)
    parent = collections.value.find(c => c.id === pid) || null
  }
  Object.assign(createDialog, {
    show: true, type, name: '', description: '', parent, addToParent: !!parent
  })
}

const handleCreate = async () => {
  if (!createDialog.name.trim()) return
  creating.value = true
  try {
    const isAlbum = createDialog.type === 'album'
    const url = isAlbum ? '/albums' : '/collections'
    const res = await api.post(url, { name: createDialog.name.trim(), description: createDialog.description })
    if (createDialog.addToParent && createDialog.parent) {
      await api.post('/collections/add', {
        collectionId: createDialog.parent.id, itemType: createDialog.type, itemId: res.data.id
      })
    }
    showNotify(t(isAlbum ? 'admin.albumCreated' : 'admin.collectionCreated'))
    pendingSelectKey = nodeKey(createDialog.type, res.data.id)
    createDialog.show = false
    await loadTree()
  } catch (e) {
    showNotify(e.response?.data?.error || t(createDialog.type === 'album' ? 'admin.failedCreateAlbum' : 'admin.failedCreateCollection'), 'error')
  } finally {
    creating.value = false
  }
}

// 相册列表只带创建者 ID，这里映射为用户名方便管理员区分不同用户的相册
const ownerName = (album) => {
  const owner = users.value.find(u => Number(u.id) === Number(album.created_by))
  return owner ? owner.username : `#${album.created_by}`
}

// 三档访问权限，与后端 AlbumVisibility* 常量一一对应
const visibilityOptions = computed(() => [
  { title: t('admin.visShared'), value: 'shared' },
  { title: t('admin.visDropbox'), value: 'dropbox' },
  { title: t('admin.visPrivate'), value: 'private' }
])

const visibilityLabel = (visibility) => t(visibilityLabelKey(visibility))

// 访问权限由后端校验：仅管理员可修改；成功后重建树以刷新节点标签
const handleUpdateVisibility = async (album, value) => {
  if (!value || value === album.visibility) return
  try {
    await api.put(`/albums/${album.id}`, { visibility: value })
    album.visibility = value
    showNotify(t('admin.visibilityUpdated'))
    await loadTree()
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.visibilityFailed'), 'error')
  }
}

// ---- 公开隐私相册的逐个用户授权 ----
const grants = ref([])
const grantsLoading = ref(false)
const grantUserId = ref(null)
const granting = ref(false)
const revoking = ref(null)

// 可授权的候选：普通用户里尚未被授权的；管理员与属主本身已有全部权限，无需授权
const grantableUsers = computed(() => {
  const granted = new Set(grants.value.map(g => g.user_id))
  const album = selectedNode.value?.raw
  return users.value.filter(u => u.role !== 'admin' && !granted.has(u.id) && u.id !== album?.created_by)
})

const loadGrants = async (albumId) => {
  grants.value = []
  grantUserId.value = null
  if (!albumId) return
  grantsLoading.value = true
  try {
    const res = await api.get(`/albums/${albumId}/grants`)
    grants.value = res.data || []
  } catch (e) {
    showNotify(e.response?.data?.error || t('common.loadFailed'), 'error')
  } finally {
    grantsLoading.value = false
  }
}

const handleAddGrant = async (album) => {
  if (!grantUserId.value) return
  granting.value = true
  try {
    const res = await api.post(`/albums/${album.id}/grants`, { user_id: grantUserId.value })
    grants.value.push(res.data)
    grantUserId.value = null
    showNotify(t('admin.grantAdded'))
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.grantFailed'), 'error')
  } finally {
    granting.value = false
  }
}

const handleRemoveGrant = async (album, grant) => {
  revoking.value = grant.user_id
  try {
    await api.delete(`/albums/${album.id}/grants/${grant.user_id}`)
    grants.value = grants.value.filter(g => g.user_id !== grant.user_id)
    showNotify(t('admin.grantRemoved'))
  } catch (e) {
    showNotify(e.response?.data?.error || t('admin.grantFailed'), 'error')
  } finally {
    revoking.value = null
  }
}
</script>

<style scoped>
/* 左侧树随页面滚动固定，右侧详情较长时仍能看到层级 */
.organize-tree-card {
  position: sticky;
  top: 16px;
}
</style>
