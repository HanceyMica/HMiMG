<template>
  <div>
    <div class="d-flex align-center mb-8">
      <v-icon size="40" color="primary" class="mr-4">mdi-account-cog</v-icon>
      <h1 class="text-h4 font-weight-bold">{{ $t('admin.accountSettings') }}</h1>
    </div>

    <ProfileForm @notify="showNotify" />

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
// 账户设置页：所有已登录用户都可以修改自己的资料与密码
import { reactive } from 'vue'
import ProfileForm from '@/components/ProfileForm.vue'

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
</script>
