<template>
  <div class="ai-chat">
    <!-- 悬浮入口 -->
    <button
      v-if="!open"
      class="ai-chat__fab"
      type="button"
      aria-label="打开 AI 答疑助手"
      title="AI 答疑助手"
      @click="openPanel"
    >
      <img src="/logo-mark.svg" alt="" class="ai-chat__fab-icon" />
    </button>

    <!-- 对话面板 -->
    <section v-else class="ai-chat__panel" aria-label="AI 答疑助手">
      <header class="ai-chat__header">
        <div class="ai-chat__title">
          <img src="/logo-mark.svg" alt="" class="ai-chat__logo" />
          <span>AI 答疑</span>
          <!-- 模型选择已移到输入框下方的操作行：它影响的是「下一次提问用哪个模型」，
               和会话切换是同一类请求级设置，放头部容易被理解成全局设置。 -->
        </div>
        <div class="ai-chat__actions">
          <!-- 新建会话必须带文字。
               原来这里是纯「＋」，和右边的「－」并排就像一对缩放按钮，
               用户第一反应是「切换/展开会话」，而不是「开一段新对话」。
               图标只做辅助，语义靠「新对话」三个字承担。 -->
          <button
            class="ai-chat__new-btn"
            type="button"
            title="开始一段新对话（当前会话仍保留在历史里）"
            aria-label="新建会话"
            :disabled="streaming"
            @click="startNewSession"
          >
            <svg
              class="ai-chat__new-icon"
              viewBox="0 0 16 16"
              width="12"
              height="12"
              fill="none"
              stroke="currentColor"
              stroke-width="1.4"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M13.5 8.6v3.9a1.5 1.5 0 0 1-1.5 1.5H3.6a1.5 1.5 0 0 1-1.5-1.5V4.6a1.5 1.5 0 0 1 1.5-1.5h3.9" />
              <path d="M11.9 1.6l2.5 2.5-5.4 5.4-2.8.3.3-2.8 5.4-5.4z" />
            </svg>
            <span>新对话</span>
          </button>
          <!-- 收起用 ×：会话不会丢，只是把面板收成右下角的悬浮球。
               「－」会加重「一对按钮」的错觉，× 是关闭面板的通用符号。 -->
          <button
            class="ai-chat__icon-btn"
            type="button"
            title="收起面板（会话保留）"
            aria-label="收起 AI 答疑面板"
            @click="closePanel"
          >
            <svg
              viewBox="0 0 16 16"
              width="12"
              height="12"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              aria-hidden="true"
            >
              <path d="M4 4l8 8M12 4l-8 8" />
            </svg>
          </button>
        </div>
      </header>

      <!-- 未登录：入口照常显示，点了告诉他要先登录 -->
      <div v-if="!loggedIn" class="ai-chat__notice">
        <p class="ai-chat__notice-title">登录后才能使用 AI 答疑助手</p>
        <p class="ai-chat__notice-desc">登录后可保存对话记录，随时回来接着聊。</p>
        <button class="btn-sm ai-chat__notice-btn" type="button" @click="goLogin">去登录</button>
      </div>

      <!-- 服务端说不可用（没配模型 / 文章不可聊） -->
      <div v-else-if="context && !context.enabled" class="ai-chat__notice">
        <p class="ai-chat__notice-title">AI 助手暂不可用</p>
        <p class="ai-chat__notice-desc">{{ context.reason || '请稍后再试' }}</p>
      </div>

      <template v-else>
        <div ref="listEl" class="ai-chat__messages">
          <div v-if="loadingHistory" class="ai-chat__hint">正在加载会话…</div>

          <!-- 空态引导 -->
          <div v-else-if="messages.length === 0" class="ai-chat__empty">
            <p class="ai-chat__empty-title">
              就{{ context?.article_title ? `《${context.article_title}》` : '这篇文章' }}提问
            </p>
            <p class="ai-chat__empty-desc">AI 会基于文章内容回答，文章里没有的会明确说没提到。</p>
            <div class="ai-chat__samples">
              <button
                v-for="s in sampleQuestions"
                :key="s"
                class="ai-chat__sample"
                type="button"
                @click="useSample(s)"
              >
                {{ s }}
              </button>
            </div>
          </div>

          <!-- 消息 -->
          <div
            v-for="m in messages"
            :key="m.key"
            class="ai-chat__msg"
            :class="`ai-chat__msg--${m.role}`"
          >
            <!-- 过程面板：像编程工具那样，把「查了什么、查到没有、花了多久」摊开。
                 只在 assistant 侧显示；user 侧没有过程可言 -->
            <div v-if="m.role === 'assistant'" class="ai-chat__steps">
              <button class="ai-chat__steps-head" type="button" @click="toggleSteps(m)">
                <span
                  class="ai-chat__steps-dot"
                  :class="{
                    'ai-chat__steps-dot--live': hasRunning(m),
                    'ai-chat__steps-dot--empty': !hasRunning(m) && !m.steps?.length
                  }"
                ></span>
                <span class="ai-chat__steps-title">{{ stepsTitle(m) }}</span>
                <span class="ai-chat__steps-chevron" :class="{ 'is-open': m.stepsOpen }">▸</span>
              </button>

              <ol v-if="m.stepsOpen && m.steps?.length" class="ai-chat__step-list">
                <li v-for="st in m.steps" :key="st.round" class="ai-chat__step">
                  <span class="ai-chat__step-round">{{ st.round }}</span>
                  <div class="ai-chat__step-body">
                    <p class="ai-chat__step-query">
                      检索「<span class="ai-chat__step-q">{{ st.query || '（无检索词）' }}</span>」
                    </p>
                    <p class="ai-chat__step-meta">
                      <span v-if="st.running" class="ai-chat__step-live">检索中…</span>
                      <template v-else>
                        <span v-if="st.hits > 0">命中 {{ st.hits }} 段</span>
                        <!-- hits=0 有两种完全不同的原因：真没命中，或压根没查
                             （资料预算用完 / 检索范围为空）。后者后端会带 note，
                             直接显示 note 才不会被误读成「检索失败」。 -->
                        <span v-else-if="st.note" class="ai-chat__step-none">{{ st.note }}</span>
                        <span v-else class="ai-chat__step-none">未命中</span>
                        <span> · {{ st.chars }} 字 · {{ st.ms }}ms</span>
                      </template>
                      <span v-if="st.degraded && st.hits > 0" class="ai-chat__step-degraded">
                        · {{ st.note || '降级' }}
                      </span>
                    </p>
                    <p v-if="st.articles?.length" class="ai-chat__step-articles">
                      来自：{{ st.articles.join('、') }}
                    </p>

                    <!-- 检索原文：默认收起、按需拉取。
                         这是「它当时到底读到了什么」的唯一凭证——只给 query 和
                         命中数是不够的，判断答案有没有忠于文章必须看原文。 -->
                    <template v-if="m.id && !st.running">
                      <button class="ai-chat__step-toggle" type="button" @click="toggleToolContent(m, st)">
                        {{ st.toolOpen ? '收起检索内容' : '查看检索内容' }}
                      </button>
                      <div v-if="st.toolOpen" class="ai-chat__tool-body">
                        <p v-if="st.loadingTools" class="ai-chat__tool-hint">加载中…</p>
                        <template v-else-if="st.toolContents && st.toolContents.length">
                          <pre v-for="t in st.toolContents" :key="t.id" class="ai-chat__tool-pre">{{ t.content }}</pre>
                        </template>
                        <p v-else class="ai-chat__tool-hint">这一轮没有保存检索内容</p>
                      </div>
                    </template>
                  </div>
                </li>
              </ol>
            </div>

            <div
              class="ai-chat__bubble"
              :class="{
                'ai-chat__bubble--refused': m.refused || m.noRetrieval,
                'ai-chat__bubble--error': m.error
              }"
            >
              <!-- 助手消息渲染 Markdown；用户消息保留换行 -->
              <MdPreview
                v-if="m.role === 'assistant' && !m.refused && !m.noRetrieval"
                :model-value="m.content || (m.streaming ? '' : '')"
                class="ai-chat__markdown"
              />
              <p v-else class="ai-chat__plain">
                <span
                  v-for="(t, i) in tokensOf(m)"
                  :key="i"
                  :class="{ 'ai-chat__pill': t.type === 'pill' }"
                  >{{ t.text }}</span
                >
              </p>

              <span v-if="m.streaming" class="ai-chat__caret" aria-hidden="true"></span>

              <p v-if="m.error" class="ai-chat__error-text">{{ m.error }}</p>
              <p v-if="m.interrupted" class="ai-chat__interrupted">（已停止生成）</p>

              <p v-if="m.refs && m.refs.length" class="ai-chat__refs">
                参考 {{ m.refs.length }} 段
              </p>
            </div>
          </div>
        </div>

        <ChatComposer
          ref="composerRef"
          :disabled="!context?.enabled"
          :streaming="streaming"
          :max-refs="maxRefs"
          :current-article-id="articleId"
          @send="onComposerSend"
          @stop="stop"
        >
          <template #toolbar>
            <!-- 会话切换：显示当前会话名，点开列出这篇文章下「我」的会话。
                 菜单向上弹——输入框贴着面板底部，向下弹会被视口裁掉。 -->
            <div ref="sessionWrapEl" class="ai-chat__session">
              <button
                class="ai-chat__session-btn"
                :class="{ 'is-open': sessionMenuOpen }"
                type="button"
                :title="sessionBtnTitle"
                :aria-expanded="sessionMenuOpen"
                @click="toggleSessionMenu"
              >
                <span class="ai-chat__session-name">{{ sessionLabel }}</span>
                <span class="ai-chat__session-caret" aria-hidden="true">&#9662;</span>
              </button>

              <div v-if="sessionMenuOpen" class="ai-chat__session-menu" role="listbox">
                <p v-if="loadingSessions" class="ai-chat__session-hint">加载中…</p>
                <p v-else-if="sessionOptions.length === 0" class="ai-chat__session-hint">
                  这篇文章还没有历史会话
                </p>
                <template v-else>
                  <p class="ai-chat__session-group">这篇对话记录（{{ sessionOptions.length }}）</p>
                  <button
                    v-for="s in sessionOptions"
                    :key="s.id"
                    class="ai-chat__session-item"
                    :class="{ 'is-current': s.id === sessionId }"
                    type="button"
                    role="option"
                    :aria-selected="s.id === sessionId"
                    @click="switchSession(s.id)"
                  >
                    <span class="ai-chat__session-item-name">{{ s.title || '未命名对话' }}</span>
                    <span class="ai-chat__session-item-meta">{{ sessionMeta(s) }}</span>
                  </button>
                </template>
              </div>
            </div>

            <!-- 多个模型时才给下拉：只有一个模型时下拉没有可选项，
                 反而让人以为还能选别的。 -->
            <select
              v-if="models.length > 1"
              class="ai-chat__model-select ai-chat__model-select--bar"
              :value="selectedModelID"
              :disabled="streaming || !context?.enabled"
              title="切换模型只影响后续消息，已有回答不受影响"
              @change="onModelChange"
            >
              <option v-for="m in models" :key="m.id" :value="m.id">{{ m.model }}</option>
            </select>
            <span v-else-if="currentModel" class="ai-chat__model ai-chat__model--bar">
              {{ currentModel }}
            </span>
          </template>
        </ChatComposer>
      </template>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MdPreview } from 'md-editor-v3'
import 'md-editor-v3/lib/preview.css'
import ChatComposer from './ChatComposer.vue'
import {
  createChatSession,
  fetchChatContext,
  fetchChatMessages,
  sendChatMessageStream,
  type ArticleRef,
  type ChatContext,
  fetchToolMessages,
  updateChatSession,
  type ChatSession,
  type ChatStep,
  type ChatToolMessage,
  type RefChunk
} from '../api/chat'
import { tokenizeMessage, type ComposerPayload, type MessageToken } from '../utils/editor-serialize'
import { showToast } from '../utils/toast'

const props = defineProps<{ articleId: number }>()

const route = useRoute()
const router = useRouter()

/** 前端本地步骤：在后端结构上补「进行中」状态与开始时间，用于实时显示「检索中…」和耗时 */
interface LocalStep extends ChatStep {
  running?: boolean
  startedAt?: number
  /** 检索原文是否展开 */
  toolOpen?: boolean
  /** 原文是否加载中 */
  loadingTools?: boolean
  /** 懒加载回来的原文（null/undefined 表示还没拉过） */
  toolContents?: ChatToolMessage[] | null
}

interface LocalMessage {
  key: string
  id: number
  role: 'user' | 'assistant'
  content: string
  model?: string
  refused?: boolean
  /** 一次检索都没成功，content 是后端固定文案 */
  noRetrieval?: boolean
  interrupted?: boolean
  error?: string
  streaming?: boolean
  refs?: RefChunk[]
  articleRefs?: ArticleRef[]
  /** 检索过程（仅 assistant） */
  steps?: LocalStep[]
  /** 过程面板是否展开 */
  stepsOpen?: boolean
  /** 实际检索轮数（来自 done 事件），用于区分「没检索」和「检索了没命中」 */
  rounds?: number
}

const open = ref(false)
const context = ref<ChatContext | null>(null)
const messages = ref<LocalMessage[]>([])
const streaming = ref(false)
const loadingHistory = ref(false)
const listEl = ref<HTMLElement | null>(null)
const composerRef = ref<InstanceType<typeof ChatComposer> | null>(null)

const sessionId = ref(0)
// 这篇文章下当前用户的会话列表（来源 GET /articles/:id/chat/context）。
//
// 为什么不每次点开都请求：context 里还带了模型列表、RAG 就绪状态等，
// 每次开菜单拉一遍纯属浪费；列表只在 ① 打开面板 ② 点开菜单 ③ 首问生成标题 三处刷新。
const sessions = ref<ChatSession[]>([])
const sessionMenuOpen = ref(false)
const loadingSessions = ref(false)
const sessionWrapEl = ref<HTMLElement | null>(null)
// 当前会话（或即将创建的那个）使用的模型配置 id。
//
// 为什么要有这个状态而不是每次都读 context.default_model_id：
//   ① 会话已存在时，它才是真正生效的那个（会话级绑定）；
//   ② 还没建会话（刚打开面板）时，用户选的模型得先记在这里，
//      等第一次发消息建会话时带进去——否则「选了模型但第一次提问还是默认模型」。
const selectedModelID = ref(0)
let abortController: AbortController | null = null
// 工具原文按「助手消息 id」缓存一次请求。
// 一条回答常有 3~5 轮检索，每轮都单独请求就是同一份列表拉 5 遍。
const toolCache = new Map<number, ChatToolMessage[]>()
// delta 节流：把高频增量合并成每 60ms 一次渲染。
// 不节流的话每个 token 都触发一次 Markdown 重渲染，长回答明显卡顿。
let flushTimer: number | null = null
let pendingText = ''

const loggedIn = computed(() => !!localStorage.getItem('token'))
const models = computed(() => context.value?.models || [])

// 优先按「当前选中的 id」映射名字：刚切完模型还没发消息时，
// 历史消息里的 model 是旧模型名，用它显示会让人以为切换没生效。
const currentModel = computed(() => {
  const hit = models.value.find((m) => m.id === selectedModelID.value)
  if (hit) return hit.model
  return messages.value.find((x) => x.role === 'assistant' && x.model)?.model || ''
})
// 后端说「最多 8 篇（含当前文章）」，前端算 pill 上限时减 1。
// 不写死 7：将来后端调这个数，前端自动跟上。
// ===== 会话框（输入框左侧） =====

// 会话还没落库时（刚点「新对话」）显示「新对话」；
// 已落库但后端还没生成标题（首问之前）时显示「未命名对话」——不能显示空字符串，
// 否则按钮会缩成只剩一个箭头的怪东西。
const sessionLabel = computed(() => {
  if (!sessionId.value) return '新对话'
  const hit = sessions.value.find((s) => s.id === sessionId.value)
  return (hit?.title || '').trim() || '未命名对话'
})

const sessionBtnTitle = computed(() => `当前会话：${sessionLabel.value}（点击切换）`)

// 菜单里不显示「当前会话」之外的特殊项：新建走右上角的「新对话」按钮。
// 列表本身已经按 last_message_at 倒序，最近聊的排最前。
const sessionOptions = computed(() => sessions.value)

const maxRefs = computed(() => Math.max((context.value?.max_ref_articles || 8) - 1, 0))
const sampleQuestions = computed(() => [
  '这篇文章主要讲了什么？',
  '文中的关键结论是怎么得出来的？',
  '有没有容易踩坑的地方？'
])

/**
 * 按 key 修改消息。
 *
 * ⚠️ 必须通过 messages.value[idx] 拿到**响应式代理**再改。
 * 直接改 push 进去时的原始对象引用不会触发渲染——表现是「流式时文字不刷新，
 * 直到流结束才一次性出现」，而且不报错，极难定位。
 */
function patchMsg(key: string, fn: (m: LocalMessage) => void) {
  const idx = messages.value.findIndex((x) => x.key === key)
  if (idx < 0) return
  fn(messages.value[idx])
}

// 历史消息里的 `/标题` 还原成 pill（按 article_refs 匹配，匹配不上退化成纯文本）
function tokensOf(m: LocalMessage): MessageToken[] {
  if (m.role !== 'user') return [{ type: 'text', text: m.content }]
  return tokenizeMessage(m.content, m.articleRefs || null)
}

// ===== 过程面板 =====

const hasRunning = (m: LocalMessage) => !!m.steps?.some((s) => s.running)

function stepsTitle(m: LocalMessage): string {
  const steps = m.steps || []
  if (steps.some((s) => s.running)) {
    return `正在检索资料…（第 ${steps.length} 轮）`
  }
  if (steps.length > 0) {
    const total = steps.reduce((n, s) => n + (s.ms || 0), 0)
    const hits = steps.reduce((n, s) => n + (s.hits || 0), 0)
    return `检索 ${steps.length} 次 · 命中 ${hits} 段 · ${total}ms`
  }
  if (m.streaming) return '正在思考…'
  if (m.refused) return '未检索（判定与文章无关）'
  // 零检索 = 模型手里只有标题没有正文，回答已被后端替换成固定提示。
  // 不能再写「直接作答」——那正是它编内容时给人的错觉。
  if (m.noRetrieval) return '未能检索到资料（未作答）'
  return '未检索资料'
}

function toggleSteps(m: LocalMessage) {
  m.stepsOpen = !m.stepsOpen
}

/**
 * 展开/收起某一轮的检索原文。
 *
 * 懒加载：第一次展开才拉。原文单条 6KB 起，一个会话里可能几十条，
 * 全部预取等于把几百 KB 白白塞进内存和网络，而用户通常只看最近一轮。
 *
 * toolContents 的三态：undefined=没拉过 / null=拉失败（可重试）/ 数组=已拉到。
 * 用 `!= null` 判断「已经有结果」，这样 [] 也会被当成已加载、不重复请求。
 *
 * ⚠️ 接口返回的是**整条助手消息**的全部工具记录（一条回答可能检索了 5 轮），
 * 必须再按 round 过滤一次。不过滤的话每一轮展开看到的都是同一份完整列表，
 * 看起来就像「五次检索结果一模一样」——而实际上每轮内容并不相同。
 */
async function toggleToolContent(m: LocalMessage, st: LocalStep) {
  st.toolOpen = !st.toolOpen
  if (!st.toolOpen || st.toolContents != null) return
  if (!m.id || !sessionId.value) {
    st.toolContents = []
    return
  }
  st.loadingTools = true
  try {
    let all = toolCache.get(m.id)
    if (!all) {
      all = await fetchToolMessages(sessionId.value, m.id)
      toolCache.set(m.id, all)
    }
    st.toolContents = all.filter((t) => t.round === st.round)
  } catch {
    st.toolContents = null
    showToast('加载检索内容失败，请稍后重试', 'error')
  } finally {
    st.loadingTools = false
  }
}

// ===== 会话 =====

const lastSessionKey = () => {
  // key 带 userId：同一台设备换账号时不会拿上一个账号的会话 id 去请求
  let uid = 'u'
  try {
    const raw = localStorage.getItem('user')
    if (raw) uid = String(JSON.parse(raw).id ?? 'u')
  } catch {
    /* user 不是合法 JSON 时用兜底 key */
  }
  return `chat_last_session:${uid}:${props.articleId}`
}

/** 会话列表项右侧的附加信息：消息条数 + 最近活动时间 */
function sessionMeta(s: ChatSession): string {
  const count = s.message_count || 0
  const time = s.last_message_at ? fmtSessionTime(s.last_message_at) : ''
  if (count <= 0) return time || '还没聊过'
  return time ? `${count} 条 · ${time}` : `${count} 条`
}

/** 今天显示时分，更早显示月/日——一年前的会话显示「13:42」毫无意义 */
function fmtSessionTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  const now = new Date()
  if (d.toDateString() === now.toDateString()) {
    return `${pad(d.getHours())}:${pad(d.getMinutes())}`
  }
  return `${d.getMonth() + 1}/${d.getDate()}`
}

/**
 * 重新拉会话列表。
 *
 * 只取 sessions 字段，其余（模型、RAG 状态、enabled）不动：
 * 把它们一起覆盖的话，万一后端此刻判定不可用，面板会直接切到「不可用」提示，
 * 正在输入的内容和上下文全丢——刷新列表不该有这种副作用。
 */
async function refreshSessions() {
  if (loadingSessions.value) return
  loadingSessions.value = true
  try {
    const ctx = await fetchChatContext(props.articleId)
    sessions.value = ctx.sessions || []
  } catch {
    // 拉不到就沿用旧列表：切会话用不了旧数据也能用，不该弹错误打断用户
  } finally {
    loadingSessions.value = false
  }
}

async function toggleSessionMenu() {
  if (streaming.value) {
    showToast('正在生成回答，稍后再切换会话', 'info')
    return
  }
  sessionMenuOpen.value = !sessionMenuOpen.value
  // 打开时静默刷新：用户可能在别的标签页或刚才的对话里新建过会话
  if (sessionMenuOpen.value) void refreshSessions()
}

function closeSessionMenu() {
  sessionMenuOpen.value = false
}

/**
 * 切换到另一个历史会话。
 *
 * ⚠️ 流式中禁止切换：此时 SSE 还在往当前消息里写，换了会话后
 * 新 token 会落到错误的对话里（内存里看不出问题，刷新后才发现串了）。
 */
async function switchSession(id: number) {
  sessionMenuOpen.value = false
  if (streaming.value || id === sessionId.value) return

  const hit = sessions.value.find((s) => s.id === id)
  sessionId.value = id
  localStorage.setItem(lastSessionKey(), String(id))
  // 模型跟着会话走：每个会话绑的是自己当时选的模型，沿用当前值会让 PATCH 悄悄改掉旧会话的绑定
  if (hit?.model_config_id) selectedModelID.value = hit.model_config_id

  // 清掉草稿：里面可能还挂着上一个会话引用过的 pill，
  // 带过去等于把 A 的上下文悄悄塞进 B
  composerRef.value?.clear()
  await loadHistory(id)
  composerRef.value?.focus()
}

/** 点击面板其它地方 / 按 Esc 关闭会话菜单 */
function onDocPointerDown(e: MouseEvent) {
  if (!sessionMenuOpen.value) return
  const wrap = sessionWrapEl.value
  if (wrap && e.target instanceof Node && wrap.contains(e.target)) return
  sessionMenuOpen.value = false
}

function onDocKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && sessionMenuOpen.value) sessionMenuOpen.value = false
}

/**
 * 首问之后后端才把会话标题写成「首问摘要」，本地列表里那条还是空标题。
 * 此时静默刷一次，否则输入框左边会一直显示「未命名对话」。
 */
function refreshTitleIfMissing() {
  if (!sessionId.value) return
  const hit = sessions.value.find((s) => s.id === sessionId.value)
  if (!hit || !hit.title) void refreshSessions()
}

function scrollToBottom() {
  nextTick(() => {
    const el = listEl.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

async function openPanel() {
  open.value = true
  if (!loggedIn.value) return
  if (!context.value) await loadContext()
  nextTick(() => composerRef.value?.focus())
}

function closePanel() {
  open.value = false
  // 面板收起不销毁会话：下次展开还是原来的对话
}

function goLogin() {
  router.push({ path: '/login', query: { redirect: route.fullPath } })
}

async function loadContext() {
  try {
    context.value = await fetchChatContext(props.articleId)
  } catch (e: any) {
    context.value = null
    if (e?.response?.status === 401) {
      localStorage.removeItem('token')
    }
    return
  }
  if (!context.value.enabled) return
  // 会话列表与 context 一次拿到：面板打开后用户第一件想做的事可能就是切回上次那个
  sessions.value = context.value.sessions || []

  // 优先 localStorage（记录「这台设备上次真正打开的那个」），服务端只作兜底
  const saved = Number(localStorage.getItem(lastSessionKey()) || 0)
  const target = saved || context.value.last_session_id
  if (target) {
    sessionId.value = target
    // 模型以**该会话实际绑定的**为准，不能用 default_model_id：
    // 后者是「最近活跃会话的模型」，而用户可能恰好停在另一个更早的会话上。
    // 列表被 50 条截断时查不到，才退回默认。
    const hit = context.value.sessions.find((x) => x.id === target)
    selectedModelID.value = hit?.model_config_id || context.value.default_model_id || 0
    await loadHistory(target)
  } else {
    // 还没建会话：先把默认模型填上，用户随时可以改，改的值会在建会话时带进去
    selectedModelID.value = context.value.default_model_id || 0
  }
}

/**
 * 切换模型。
 *
 * 两种情形必须分开处理：
 *   - 会话已存在 → PATCH 落库，后续消息立即用新模型
 *   - 会话还没建 → 只改本地，等第一次发消息创建会话时带上
 *
 * 失败要回滚并提示。静默失败最糟：用户以为换了模型，实际还在用旧的，
 * 而且是「同一句话问两遍答案质量不同」这种没法复现的现象。
 */
async function onModelChange(e: Event) {
  const el = e.target as HTMLSelectElement
  const next = Number(el.value)
  const prev = selectedModelID.value
  if (!next || next === prev) return
  selectedModelID.value = next

  if (!sessionId.value) return // 还没建会话，建的时候带进去
  try {
    await updateChatSession(sessionId.value, { model_config_id: next })
  } catch {
    selectedModelID.value = prev
    // 受控回滚：select 是 :value 绑定的，改回 ref 后需要手工同步 DOM，
    // 否则界面还停在新选项上，和实际生效的模型不一致。
    el.value = String(prev)
    showToast('切换模型失败，请稍后重试', 'error')
  }
}

// 历史请求序号：快速连点会话时，先发的响应可能后到，
// 不比对序号就会用 A 的消息覆盖已经切到 B 的列表。
let historySeq = 0

async function loadHistory(id: number) {
  const seq = ++historySeq
  loadingHistory.value = true
  try {
    const res = await fetchChatMessages(id, 0, 30)
    if (seq !== historySeq) return
    messages.value = res.list.map((m) => ({
      key: `db-${m.id}`,
      id: m.id,
      role: m.role,
      content: m.content,
      model: m.model,
      refused: m.refused,
      noRetrieval: m.no_retrieval,
      interrupted: m.interrupted,
      error: m.error,
      refs: m.refs || undefined,
      articleRefs: m.article_refs || undefined,
      steps: (m.steps || []) as LocalStep[],
      // 历史消息默认收起：翻旧对话时一屏塞满过程细节会盖住答案本身
      stepsOpen: false,
      rounds: m.steps?.length || 0
    }))
    scrollToBottom()
  } catch (e: any) {
    if (seq !== historySeq) return
    if (e?.response?.status === 404) {
      // 只有「会话确实没了」才清本地记录：清掉后下次打开回到空态，不弹错误。
      localStorage.removeItem(lastSessionKey())
      sessionId.value = 0
      messages.value = []
    } else {
      // 断网 / 500 / 超时都不是「会话没了」。旧实现把它们一并当成删除，
      // 用户会看到对话凭空消失——这里保留状态，只提示重试。
      showToast('加载对话失败，请稍后重试', 'error')
    }
  } finally {
    if (seq === historySeq) loadingHistory.value = false
  }
}

function startNewSession() {
  if (streaming.value) return
  closeSessionMenu()
  sessionId.value = 0
  messages.value = []
  localStorage.removeItem(lastSessionKey())
  composerRef.value?.clear()
  // 模型保持用户当前的选择，不重置回默认：
  // 他刚刚可能就是为了换模型才新建会话的。
}

function useSample(text: string) {
  void onComposerSend({ text, articleIds: [], refs: [] })
}

// ===== 发消息 =====

async function onComposerSend(payload: ComposerPayload) {
  const text = payload.text.trim()
  if (!text || streaming.value) return

  streaming.value = true

  const userKey = `local-u-${Date.now()}`
  messages.value.push({
    key: userKey,
    id: 0,
    role: 'user',
    content: text,
    // 回显时用序列化时收集的 refs（含完整标题），刚发出去的消息也能显示 pill
    articleRefs: payload.refs
  })

  const asstKey = `local-a-${Date.now()}`
  messages.value.push({
    key: asstKey,
    id: 0,
    role: 'assistant',
    content: '',
    streaming: true,
    steps: [],
    // 新消息默认展开：用户提问后第一件事就是想知道「它在干什么」
    stepsOpen: true
  })
  scrollToBottom()

  try {
    if (!sessionId.value) {
      const session = await createChatSession(
        props.articleId,
        selectedModelID.value || context.value?.default_model_id || 0
      )
      sessionId.value = session.id
      localStorage.setItem(lastSessionKey(), String(session.id))
    }

    abortController = new AbortController()
    await sendChatMessageStream(
      sessionId.value,
      { content: text, articleIds: payload.articleIds },
      {
        onMeta: (meta) => {
          patchMsg(asstKey, (m) => {
            m.id = meta.assistant_message_id
            m.model = meta.model
          })
          // 服务端会把校验通过的引用回传：以它为准（被下架的文章会被剔除）
          if (meta.article_refs?.length) {
            patchMsg(userKey, (m) => {
              m.articleRefs = meta.article_refs
            })
          }
        },
        onTool: (tool) => {
          patchMsg(asstKey, (m) => {
            if (!m.steps) m.steps = []

            if (tool.phase === 'start') {
              // 按 round 幂等：同一轮已经建过就只刷新字段，不再追加。
              // 流式 tool_call 是分片到达的，服务端没合并干净时会重发 start，
              // 前端若直接 push 就会出现「检索 4 次列出 6 条」这种幽灵条目。
              const exist = m.steps.find((x) => x.round === tool.round)
              if (exist) {
                exist.tool = tool.name || exist.tool
                exist.query = tool.query || exist.query
                exist.running = true
                exist.startedAt = exist.startedAt || Date.now()
              } else {
                m.steps.push({
                  round: tool.round,
                  tool: tool.name || '',
                  query: tool.query || '',
                  hits: 0,
                  chars: 0,
                  ms: 0,
                  running: true,
                  startedAt: Date.now()
                })
              }
              return
            }

            // end：优先按 round 精确配对（并行调用时也能对上），
            // 对不上再退化到「最早的一条未完成」——FIFO 而不是 LIFO：
            // 检索按发起顺序执行，LIFO 会让后发的先被认领，前面那条永远转圈。
            const target =
              m.steps.find((x) => x.round === tool.round && x.running) ||
              m.steps.find((x) => x.running)
            if (target) {
              target.hits = tool.hits ?? 0
              target.chars = tool.chars ?? 0
              target.articles = tool.articles || []
              target.ms = target.startedAt ? Date.now() - target.startedAt : 0
              target.running = false
            }
          })
          scrollToBottom()
        },
        onRefs: (chunks) => {
          patchMsg(asstKey, (m) => {
            m.refs = chunks
          })
        },
        onDelta: (delta) => {
          pendingText += delta
          if (flushTimer === null) {
            flushTimer = window.setTimeout(() => {
              flushTimer = null
              const chunk = pendingText
              pendingText = ''
              patchMsg(asstKey, (m) => {
                m.content += chunk
              })
              scrollToBottom()
            }, 60)
          }
        },
        onDone: (done) => {
          const rest = pendingText
          pendingText = ''
          patchMsg(asstKey, (m) => {
            if (rest) m.content += rest
            m.id = done.assistant_message_id
            m.refused = done.refused
            m.noRetrieval = done.no_retrieval
            m.interrupted = done.interrupted
            m.streaming = false
            m.rounds = done.rounds
            // 拒答 / 零检索：后端已把正文换成固定文案，流式期间推出去的内容必须用
            // done.content 覆盖掉——否则气泡里会是「没有检索到资料」+ 一大段编造正文。
            // 同时把未结束的检索步骤收尾，避免面板一直转圈。
            if ((done.refused || done.no_retrieval) && done.content) {
              m.content = done.content
              if (m.steps) m.steps.forEach((st) => (st.running = false))
            }
            // 以服务端记录为准覆盖本地拼的步骤：
            // 流式期间是靠 tool 事件一帧帧拼的，任何一帧丢了过程就残缺，
            // 而 done 里的 steps 是 tool 自己写的权威数据（含耗时、命中数、降级原因）。
            if (done.steps) {
              // 按 round 把前端已有的展开状态带过去：用户可能在最后一轮刚结束时
              // 就点开了原文，直接整体替换会让面板自己收起来。
              const prev = new Map((m.steps || []).map((s) => [s.round, s]))
              m.steps = done.steps.map((st) => {
                const old = prev.get(st.round)
                return {
                  ...st,
                  running: false,
                  toolOpen: old?.toolOpen,
                  loadingTools: old?.loadingTools,
                  toolContents: old?.toolContents
                }
              })
            }
            // 首问已落库，会话标题这时才由后端生成：静默刷一次列表，
            // 让输入框左边的名字从「未命名对话」变成真正的标题
            refreshTitleIfMissing()
          })
          scrollToBottom()
        },
        onError: (_code, message) => {
          // partial 时也走这里：已生成的内容必须保留，只补一行错误说明
          const rest = pendingText
          pendingText = ''
          patchMsg(asstKey, (m) => {
            if (rest) m.content += rest
            m.streaming = false
            m.error = message
            // 步骤必须收尾：stepsTitle 优先看「有没有 running」，
            // 不清的话面板会永远显示「正在检索资料…」，状态点也一直在闪。
            if (m.steps) m.steps.forEach((st) => (st.running = false))
          })
        }
      },
      abortController.signal
    )
  } catch (e: any) {
    const rest = pendingText
    pendingText = ''
    patchMsg(asstKey, (m) => {
      if (rest) m.content += rest
      m.streaming = false
      // 同 onError：中断/断网时也要把未完成的步骤收尾
      if (m.steps) m.steps.forEach((st) => (st.running = false))
      // 用户主动停止不算错误，保留已生成的内容
      if (e?.name === 'AbortError') {
        m.interrupted = true
      } else {
        m.error = e?.message || '网络异常，请稍后重试'
      }
    })
  } finally {
    if (flushTimer !== null) {
      window.clearTimeout(flushTimer)
      flushTimer = null
    }
    streaming.value = false
    abortController = null
    scrollToBottom()
  }
}

function stop() {
  abortController?.abort()
}

// 切文章：面板内容必须重置，否则会把上一篇文章的对话带过来
watch(
  () => props.articleId,
  async () => {
    abortController?.abort()
    messages.value = []
    sessionId.value = 0
    selectedModelID.value = 0
    context.value = null
    composerRef.value?.clear()
    if (open.value && loggedIn.value) await loadContext()
  }
)

onMounted(() => {
  // 捕获阶段不必要，会话菜单只需要「点到外面就关」
  document.addEventListener('mousedown', onDocPointerDown)
  document.addEventListener('keydown', onDocKeydown)
})

onBeforeUnmount(() => {
  abortController?.abort()
  if (flushTimer !== null) window.clearTimeout(flushTimer)
  document.removeEventListener('mousedown', onDocPointerDown)
  document.removeEventListener('keydown', onDocKeydown)
})
</script>

<style scoped>
/* 入口按钮：与详情页浮层同一层级（NavBar 是 100/110，弹窗 200） */
.ai-chat__fab {
  position: fixed;
  right: 24px;
  bottom: 24px;
  z-index: 900;
  width: 52px;
  height: 52px;
  border: 1px solid var(--border);
  border-radius: 50%;
  background: var(--surface-strong);
  box-shadow: var(--shadow-soft);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: transform var(--transition-base), box-shadow var(--transition-base);
}

.ai-chat__fab:hover {
  transform: translateY(-2px);
  box-shadow: var(--shadow-md);
}

.ai-chat__fab-icon {
  width: 28px;
  height: 28px;
}

.ai-chat__panel {
  position: fixed;
  right: 24px;
  bottom: 24px;
  z-index: 910;
  width: 388px;
  height: min(640px, calc(100vh - 120px));
  display: flex;
  flex-direction: column;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--surface-strong);
  box-shadow: var(--shadow-md);
  overflow: hidden;
}

.ai-chat__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 14px;
  border-bottom: 1px solid var(--border);
  background: var(--surface-soft);
}

.ai-chat__title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 600;
  color: var(--text-strong);
  font-size: 0.9rem;
  /* 面板固定 388px，右侧多了「新对话」之后标题区必须让位，
     否则长模型名会把按钮挤到换行。 */
  min-width: 0;
}

.ai-chat__logo {
  width: 20px;
  height: 20px;
}

.ai-chat__model {
  font-weight: 400;
  font-size: 0.72rem;
  color: var(--text-faint);
  max-width: 110px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 模型选择：用原生 select 而不是自绘浮层。
   380px 宽的面板里，自绘下拉要处理定位、层级、点击外部关闭，
   而原生 select 在移动端直接唤起系统选择器，键盘也能操作，成本最低。 */
.ai-chat__model-select {
  max-width: 140px;
  /* 允许被压缩：标题区是 flex 容器，select 有默认 min-width:auto，
     长模型名在窄屏会把「新对话」按钮顶出面板。 */
  min-width: 0;
  padding: 1px 2px 1px 6px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface-strong);
  color: var(--text-muted);
  font-size: 0.72rem;
  font-family: inherit;
  cursor: pointer;
  /* 保留原生下拉箭头：这是「可以点」的唯一视觉线索。
     用 appearance:none 抹掉它等于让这个控件看起来像一段静态文字。 */
}

.ai-chat__model-select:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--text-secondary);
}

.ai-chat__model-select:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

/* ===== 输入框操作行：会话框 + 模型 ===== */

/* 会话框吃掉剩余宽度。不给 max-width：真正防挤出的是「发送」的 flex:0 0 auto，
   用百分比上限反而会让会话名过早出现省略号。 */
.ai-chat__session {
  flex: 1 1 auto;
  min-width: 0;
}

.ai-chat__session-btn {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  height: 30px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface-strong);
  color: var(--text-secondary);
  font-size: 0.75rem;
  font-family: inherit;
  cursor: pointer;
  transition: border-color 0.18s ease, color 0.18s ease;
}

.ai-chat__session-btn:hover,
.ai-chat__session-btn.is-open {
  border-color: var(--border-strong);
  color: var(--text-strong);
}

.ai-chat__session-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: left;
}

.ai-chat__session-caret {
  flex: 0 0 auto;
  font-size: 0.62rem;
  color: var(--text-faint);
}

/* 菜单向上弹：输入框贴着面板底部，向下弹会被裁掉。
   定位父级是 .composer（不是按钮）：bottom 从 composer 底边算起，
   66px = 12 内边距 + 34 按钮行 + 8 间距 + 12 空隙，正好落在输入框上沿之上，
   不会盖住 placeholder。 */
.ai-chat__session-menu {
  position: absolute;
  left: 12px;
  bottom: 66px;
  z-index: 6;
  /* 不超过面板：按 composer 宽度收一点，避免菜单右边被面板裁掉 */
  width: min(300px, calc(100% - 24px));
  max-height: 240px;
  overflow: hidden auto;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--surface-strong);
  box-shadow: var(--shadow-md);
}

.ai-chat__session-group {
  margin: 4px 6px 6px;
  font-size: 0.68rem;
  color: var(--text-faint);
}

.ai-chat__session-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 6px 8px;
  border: none;
  border-radius: 8px;
  background: none;
  color: var(--text-secondary);
  font-family: inherit;
  font-size: 0.76rem;
  text-align: left;
  cursor: pointer;
}

.ai-chat__session-item:hover {
  background: var(--surface-soft);
}

.ai-chat__session-item.is-current {
  background: var(--accent-soft);
  color: var(--accent-500);
}

.ai-chat__session-item-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ai-chat__session-item-meta {
  flex: 0 0 auto;
  font-size: 0.66rem;
  color: var(--text-faint);
}

.ai-chat__session-hint {
  margin: 0;
  padding: 10px;
  text-align: center;
  font-size: 0.74rem;
  color: var(--text-faint);
}

/* 操作行里的模型控件：比原来头部那版窄，把宽度让给会话名 */
.ai-chat__model-select--bar {
  flex: 0 1 auto;
  max-width: 118px;
}

.ai-chat__model--bar {
  flex: 0 1 auto;
  max-width: 118px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 0.72rem;
}

.ai-chat__actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: 0 0 auto;
}

/* 新建会话：图标 + 文字，做成一个窄胶囊而不是正方形图标按钮。
   它和「收起」在视觉上必须是两类东西——一个是「开新的」，一个是「关掉」。 */
.ai-chat__new-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 26px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface-strong);
  color: var(--text-secondary);
  font-size: 0.72rem;
  font-family: inherit;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
}

.ai-chat__new-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--text-strong);
  background: var(--surface-soft);
}

.ai-chat__new-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.ai-chat__new-icon {
  flex: 0 0 auto;
}

.ai-chat__icon-btn {
  width: 26px;
  height: 26px;
  padding: 0;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface-strong);
  color: var(--text-secondary);
  cursor: pointer;
  line-height: 1;
  /* 里面现在是 SVG，必须自己居中；纯文字时代靠 line-height 就够 */
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.ai-chat__icon-btn:hover {
  border-color: var(--border-strong);
  color: var(--text-strong);
}

.ai-chat__icon-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.ai-chat__messages {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  background: var(--surface-soft);
}

.ai-chat__hint,
.ai-chat__empty-desc {
  color: var(--text-muted);
  font-size: 0.8rem;
  text-align: center;
}

.ai-chat__empty {
  margin: auto 0;
  text-align: center;
  padding: 12px;
}

.ai-chat__empty-title {
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 6px;
}

.ai-chat__samples {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 12px;
}

.ai-chat__sample {
  padding: 7px 10px;
  border: 1px dashed var(--border-strong);
  border-radius: 10px;
  background: var(--surface-strong);
  color: var(--text-secondary);
  font-size: 0.8rem;
  cursor: pointer;
  text-align: left;
}

.ai-chat__sample:hover {
  border-color: var(--primary-400);
  color: var(--primary-700);
}

.ai-chat__msg {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.ai-chat__msg--user {
  align-items: flex-end;
}

.ai-chat__bubble {
  max-width: 88%;
  padding: 9px 12px;
  border-radius: 12px;
  font-size: 0.85rem;
  line-height: 1.6;
  color: var(--text-strong);
  background: var(--surface-strong);
  border: 1px solid var(--border);
  overflow-wrap: anywhere;
}

.ai-chat__msg--user .ai-chat__bubble {
  background: var(--primary-soft);
  border-color: rgba(16, 185, 129, 0.3);
}

/* 拒答不是错误，是设计好的边界：用低调灰条，不要红框 */
.ai-chat__bubble--refused {
  background: var(--surface-soft);
  border-style: dashed;
  color: var(--text-muted);
}

.ai-chat__bubble--error {
  border-color: rgba(220, 38, 38, 0.3);
}

.ai-chat__plain {
  white-space: pre-wrap;
  margin: 0;
}

.ai-chat__markdown :deep(.md-editor-preview) {
  background: transparent;
  font-size: 0.85rem;
}

.ai-chat__caret {
  display: inline-block;
  width: 6px;
  height: 14px;
  margin-left: 2px;
  vertical-align: text-bottom;
  background: var(--primary-500);
  animation: ai-chat-blink 1s steps(2, start) infinite;
}

@keyframes ai-chat-blink {
  to {
    visibility: hidden;
  }
}

/* ===== 过程面板 ===== */

.ai-chat__steps {
  max-width: 88%;
  width: 100%;
  font-size: 0.74rem;
}

.ai-chat__steps-head {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 5px 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface-strong);
  color: var(--text-muted);
  font-size: 0.74rem;
  text-align: left;
  cursor: pointer;
}

.ai-chat__steps-head:hover {
  border-color: var(--border-strong);
  color: var(--text-secondary);
}

/* 状态点：进行中时闪烁，让用户知道它还在跑 */
.ai-chat__steps-dot {
  flex-shrink: 0;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--primary-500);
}

.ai-chat__steps-dot--live {
  animation: ai-chat-pulse 1s ease-in-out infinite;
}

.ai-chat__steps-dot--empty {
  background: var(--text-faint);
}

@keyframes ai-chat-pulse {
  50% {
    opacity: 0.25;
  }
}

.ai-chat__steps-title {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ai-chat__steps-chevron {
  flex-shrink: 0;
  transition: transform 0.18s ease;
}

.ai-chat__steps-chevron.is-open {
  transform: rotate(90deg);
}

.ai-chat__step-list {
  margin: 6px 0 0;
  padding: 8px 10px;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface-soft);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ai-chat__step {
  display: flex;
  gap: 8px;
}

.ai-chat__step-round {
  flex-shrink: 0;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--accent-soft);
  color: var(--accent-500);
  font-size: 0.66rem;
  font-weight: 600;
  line-height: 16px;
  text-align: center;
}

.ai-chat__step-body {
  flex: 1;
  min-width: 0;
}

.ai-chat__step-query {
  margin: 0;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}

.ai-chat__step-q {
  color: var(--text-strong);
  font-weight: 600;
}

.ai-chat__step-meta {
  margin: 2px 0 0;
  color: var(--text-faint);
}

.ai-chat__step-live {
  color: var(--primary-600);
}

.ai-chat__step-none {
  color: var(--warning);
}

.ai-chat__step-degraded {
  color: var(--warning);
}

.ai-chat__step-toggle {
  margin-top: 4px;
  padding: 0;
  border: none;
  background: none;
  color: var(--accent-500);
  font-size: 0.72rem;
  font-family: inherit;
  cursor: pointer;
  text-decoration: underline;
}

.ai-chat__step-toggle:hover {
  color: var(--accent-600, var(--accent-500));
}

/* 检索原文：等宽换行显示，限高内滚。
   不做 Markdown 渲染——这里是给用户核对「模型读到了什么」的原始材料，
   渲染成富文本反而会掩盖分段的边界（[1] 《标题》· 小节）。 */
.ai-chat__tool-body {
  margin-top: 4px;
  padding: 6px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface-strong);
  max-height: 240px;
  overflow-y: auto;
}

.ai-chat__tool-pre {
  margin: 0 0 8px;
  font-family: inherit;
  font-size: 0.7rem;
  line-height: 1.55;
  color: var(--text-secondary);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.ai-chat__tool-pre:last-child {
  margin-bottom: 0;
}

.ai-chat__tool-hint {
  margin: 0;
  font-size: 0.72rem;
  color: var(--text-faint);
}

.ai-chat__step-articles {
  margin: 2px 0 0;
  color: var(--text-faint);
  overflow-wrap: anywhere;
}

.ai-chat__error-text {
  margin: 6px 0 0;
  font-size: 0.75rem;
  color: var(--danger);
}

.ai-chat__interrupted {
  margin: 6px 0 0;
  font-size: 0.75rem;
  color: var(--text-faint);
}

.ai-chat__refs {
  margin: 6px 0 0;
  font-size: 0.72rem;
  color: var(--text-faint);
}

/* 历史消息里的引用 pill（只读展示，样式与输入框里的保持一致） */
.ai-chat__pill {
  display: inline-block;
  margin: 0 2px;
  padding: 1px 6px;
  border-radius: 6px;
  background: var(--accent-soft);
  color: var(--accent-500);
  font-weight: 600;
  font-size: 0.95em;
  white-space: nowrap;
}

.ai-chat__notice {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 24px;
  text-align: center;
}

.ai-chat__notice-title {
  font-weight: 600;
  color: var(--text-strong);
}

.ai-chat__notice-desc {
  font-size: 0.8rem;
  color: var(--text-muted);
}

.ai-chat__notice-btn {
  margin-top: 8px;
}

@media (max-width: 768px) {
  .ai-chat__panel {
    right: 0;
    bottom: 0;
    width: 100%;
    height: 100%;
    border-radius: 0;
  }
}
</style>
