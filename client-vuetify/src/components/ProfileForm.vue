<template>
  <v-card border flat class="pa-6 rounded-lg" :max-width="maxWidth" style="margin: 0 auto; width: 100%;">
    <v-form @submit.prevent="handleSubmit">
      <v-row>
        <v-col cols="12" md="6">
          <v-text-field v-model="profile.username" :label="$t('login.username')" variant="outlined" density="comfortable" prepend-inner-icon="mdi-account"></v-text-field>
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field v-model="profile.email" :label="$t('login.email')" variant="outlined" density="comfortable" prepend-inner-icon="mdi-email"></v-text-field>
        </v-col>
        <v-col cols="12">
          <v-text-field v-model="profile.phone" :label="$t('login.phone')" variant="outlined" density="comfortable" prepend-inner-icon="mdi-phone"></v-text-field>
        </v-col>
      </v-row>

      <v-divider class="my-6"></v-divider>
      <div class="text-subtitle-1 font-weight-bold mb-4">{{ $t('admin.passwordHelp') }}</div>

      <v-row>
        <v-col cols="12">
          <v-text-field v-model="profile.oldPassword" :label="$t('admin.oldPassword')" type="password" variant="outlined" density="comfortable" prepend-inner-icon="mdi-lock-reset" autocomplete="current-password"></v-text-field>
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field v-model="profile.password" :label="$t('admin.newPassword')" type="password" variant="outlined" density="comfortable" prepend-inner-icon="mdi-lock-plus" autocomplete="new-password"></v-text-field>
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field v-model="profile.confirmPassword" :label="$t('admin.confirmPassword')" type="password" variant="outlined" density="comfortable" prepend-inner-icon="mdi-lock-check" autocomplete="new-password"></v-text-field>
        </v-col>
      </v-row>
      <v-btn type="submit" color="primary" class="mt-6 px-8" size="large" :loading="saving">{{ $t('admin.updateProfile') }}</v-btn>
    </v-form>
  </v-card>
</template>

<script setup>
// 个人资料与密码修改表单：管理员后台与"账户设置"页共用
import { ref, reactive } from 'vue'
import { useRouter } from 'vue-router'
import { useUserStore } from '@/store/user'
import { useI18n } from 'vue-i18n'
import api from '@/lib/api'

const props = defineProps({
  maxWidth: { type: [Number, String], default: 800 },
})
// 通知文案由外层页面展示
const emit = defineEmits(['notify'])

const router = useRouter()
const userStore = useUserStore()
const { t } = useI18n()
const saving = ref(false)

const profile = reactive({
  username: userStore.user?.username || '',
  email: userStore.user?.email || '',
  phone: userStore.user?.phone || '',
  oldPassword: '',
  password: '',
  confirmPassword: ''
})

const handleSubmit = async () => {
  if (!profile.username.trim()) {
    emit('notify', t('login.required') + t('login.username'), 'error')
    return
  }
  if (profile.password && profile.password !== profile.confirmPassword) {
    emit('notify', t('admin.passwordMismatch'), 'error')
    return
  }
  saving.value = true
  try {
    const res = await api.put('/admin/update', profile)
    if (res.data.passwordChanged) {
      emit('notify', t('admin.changePasswordSuccess'))
      // 旧令牌已失效，稍后回到登录页
      setTimeout(() => {
        userStore.logout()
        router.push('/login')
      }, 2000)
      return
    }
    // 同步页面上显示的用户名与邮箱（接口不返回用户信息，直接使用表单中的新值）
    const updated = {
      ...userStore.user,
      username: profile.username.trim(),
      email: profile.email,
      phone: profile.phone
    }
    userStore.setUser(updated, userStore.token)
    emit('notify', t('admin.profileUpdated'))
  } catch (e) {
    emit('notify', e.response?.data?.error || t('admin.profileFailed'), 'error')
  } finally {
    saving.value = false
  }
}
</script>
