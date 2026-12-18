import { createApp, h } from 'vue'
import { createI18n } from 'vue-i18n'
import TokenActivityHeatmap from '@/components/user/dashboard/TokenActivityHeatmap.vue'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import './style.css'

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  fallbackLocale: 'en',
  messages: { zh, en },
})

createApp({
  render: () =>
    h('div', { class: 'min-h-screen bg-gray-50 p-6 dark:bg-dark-950' }, [
      h('div', { class: 'mx-auto max-w-[1440px]' }, [h(TokenActivityHeatmap, { admin: true })]),
    ]),
})
  .use(i18n)
  .mount('#app')
