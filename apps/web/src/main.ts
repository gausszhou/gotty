import { createApp, defineComponent, h } from 'vue'
import { createRouter, createWebHashHistory, RouterView, useRoute } from 'vue-router'
import App from './App.vue'
import CaptureView from './components/CaptureView.vue'
import WatchView from './components/WatchView.vue'
// 唯一全局样式入口(html/body 锁滚动、xterm 字体),构建时内联进 main.js
import './style/index.css'
import { applyTheme, currentThemePref, watchSystemTheme } from './utils/theme'
import { applyLang, currentLangPref, watchSystemLang } from './utils/i18n'
import { applyFontSizePref, currentFontSizePref, watchFontSizeStorage } from './utils/fontSize'
import { installViewportHeight } from './utils/viewport'

// 捕获/截图专用渲染页与用户日常多会话管理页分离:
//   /              日常页(TabBar + 清单 + 轮询)
//   #/capture/:sid 纯渲染页(无 UI 杂项,供 capture --engine browser 截图)
//   #/watch/:sid   只读观看页(屏幕镜像,不 attach、不抢占驱动者)
const router = createRouter({
    history: createWebHashHistory(),
    routes: [
        { path: '/', component: App },
        { path: '/capture/:sid', component: CaptureView },
        { path: '/watch/:sid', component: WatchView },
        { path: '/:pathMatch(.*)*', redirect: '/' },
    ],
})

// mount 前应用持久化主题偏好:<html data-theme=...> 驱动 CSS 变量,避免首帧闪烁。
// 偏好为 system(默认)时按系统亮/暗解析;并订阅系统切换,运行中也能跟随。
applyTheme(currentThemePref())
watchSystemTheme()

// 语言同理:偏好为 system(默认)时按系统/浏览器语言解析,并订阅 languagechange。
// 放在 mount 前,首帧文案就是正确语言,不会"先中文再变英文"。
applyLang(currentLangPref())
watchSystemLang()

// 终端字号偏好(默认 14px):写 --term-font-size,Terminal.vue 启动时读取。
applyFontSizePref(currentFontSizePref())
watchFontSizeStorage()

// 移动端软键盘避让:把实际可见高度写进 --app-h(桌面环境直接跳过)。
installViewportHeight()

// 按 fullPath 作为 key:hash 路由下同组件的参数变化(如从一个观看链接切到
// 另一个)不会重建组件,而 WatchView/CaptureView 的 sid 在 setup 时取一次 ——
// 不换 key 会把新 id 渲染进旧连接。
const Root = defineComponent({
    setup() {
        const route = useRoute()
        return () => h(RouterView, { key: route.fullPath })
    },
})

createApp(Root).use(router).mount('#app')
