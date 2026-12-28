<template>
  <RouterView />
  <SiteFooter v-if="showFooter" />
  <ToastContainer />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import ToastContainer from './components/ToastContainer.vue'
import SiteFooter from './components/SiteFooter.vue'

// 全站底部备案号（工信部要求：网站最下方展示备案号并链接到 beian.miit.gov.cn）。
// 后台管理页是整屏锁定布局，登录/注册页是居中卡片，这几类页面不展示。
const HIDE_FOOTER_PATHS = ['/login', '/register', '/forgot-password']

const route = useRoute()
const showFooter = computed(
  () => !route.path.startsWith('/admin') && !HIDE_FOOTER_PATHS.includes(route.path)
)
</script>
