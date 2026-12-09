<script setup>
import { computed, ref, watch } from 'vue'
import { Plus, Trash2, X, FolderOpen, Sparkles, RefreshCw } from 'lucide-vue-next'
import VariablePicker from './VariablePicker.vue'
import {
  NODE_CATALOG,
  CATEGORY_META,
  CONDITION_OPERATORS,
  CONTINUE_ON_ERROR_TYPES,
  getNodeType,
  getUpstreamNodes,
  buildCommandAiContext
} from './schema.js'

const props = defineProps({
  node: { type: Object, required: true },
  nodes: { type: Array, required: true },
  edges: { type: Array, required: true },
  modelOptions: { type: Array, default: () => [] },
  currentModel: { type: String, default: '' },
  pickLocalFile: { type: Function, required: true },
  askAiCommand: { type: Function, default: null }
})

const emit = defineEmits(['changed', 'delete-node', 'remove-handle-edges', 'close'])

const nodeType = computed(() => getNodeType(props.node))
const meta = computed(() => NODE_CATALOG[nodeType.value] || {})
const accent = computed(() => CATEGORY_META[meta.value.category]?.color || '#6bf1d0')
const upstreamGroups = computed(() => getUpstreamNodes(props.nodes, props.edges, props.node.id))
const outputFields = computed(() => meta.value.outputFields?.(props.node) || [])
const supportsContinueOnError = computed(() => CONTINUE_ON_ERROR_TYPES.has(nodeType.value))

function markChanged() {
  emit('changed')
}

function appendToken(obj, key, token, replace = false) {
  if (replace) {
    obj[key] = token
  } else {
    obj[key] = (obj[key] || '') + token
  }
  markChanged()
}

function addStartVariable() {
  const vars = props.node.data.variables || (props.node.data.variables = [])
  let idx = vars.length + 1
  while (vars.some(v => v.key === `param_${idx}`)) idx++
  vars.push({
    key: `param_${idx}`,
    label: `参数 ${idx}`,
    type: 'text',
    required: true,
    defaultValue: '',
    options: []
  })
  markChanged()
}

function removeStartVariable(idx) {
  props.node.data.variables.splice(idx, 1)
  markChanged()
}

function updateSelectOptions(variable, text) {
  variable.options = String(text || '')
    .split(/[,，\n]/)
    .map(s => s.trim())
    .filter(Boolean)
  markChanged()
}

function addEndOutput() {
  const outputs = props.node.data.outputs || (props.node.data.outputs = [])
  let idx = outputs.length + 1
  while (outputs.some(o => o.key === `result_${idx}`)) idx++
  outputs.push({
    key: `result_${idx}`,
    label: `输出 ${idx}`,
    valueTemplate: ''
  })
  markChanged()
}

function removeEndOutput(idx) {
  props.node.data.outputs.splice(idx, 1)
  markChanged()
}

function addClassifierClass() {
  const classes = props.node.data.classes || (props.node.data.classes = [])
  let idx = classes.length + 1
  while (classes.some(c => c.id === `c${idx}`)) idx++
  classes.push({
    id: `c${idx}`,
    name: `分类 ${idx}`,
    description: ''
  })
  markChanged()
}

function removeClassifierClass(idx) {
  const [removed] = props.node.data.classes.splice(idx, 1)
  if (removed?.id) {
    emit('remove-handle-edges', props.node.id, 'class_' + removed.id)
  }
  markChanged()
}

function addIfBranch() {
  const branches = props.node.data.branches || (props.node.data.branches = [])
  let idx = branches.length + 1
  while (branches.some(b => b.id === `branch_${idx}`)) idx++
  branches.push({
    id: `branch_${idx}`,
    label: branches.length === 0 ? 'IF' : `ELIF ${branches.length}`,
    logic: 'and',
    conditions: [{ variable: '', operator: 'equals', value: '' }]
  })
  markChanged()
}

function removeIfBranch(idx) {
  const [removed] = props.node.data.branches.splice(idx, 1)
  if (removed?.id) {
    emit('remove-handle-edges', props.node.id, removed.id)
  }
  markChanged()
}

function addCondition(branch) {
  branch.conditions = branch.conditions || []
  branch.conditions.push({ variable: '', operator: 'equals', value: '' })
  markChanged()
}

function removeCondition(branch, idx) {
  branch.conditions.splice(idx, 1)
  markChanged()
}

function operatorNeedsValue(op) {
  const item = CONDITION_OPERATORS.find(o => o.value === op)
  return item ? item.needsValue : true
}

function addHeader() {
  props.node.data.headers = props.node.data.headers || []
  props.node.data.headers.push({ key: '', value: '' })
  markChanged()
}

function removeHeader(idx) {
  props.node.data.headers.splice(idx, 1)
  markChanged()
}

async function pickUploadSource() {
  const file = await props.pickLocalFile()
  if (file) {
    props.node.data.source = file
    markChanged()
  }
}

const aiCmdOpen = ref(false)
const aiCmdPrompt = ref('')
const aiCmdLoading = ref(false)
const aiCmdError = ref('')
const aiCmdQuestion = ref('')
const aiCmdPreview = ref(null)

watch(
  () => props.node.id,
  () => {
    aiCmdOpen.value = false
    aiCmdPrompt.value = ''
    aiCmdLoading.value = false
    aiCmdError.value = ''
    aiCmdQuestion.value = ''
    aiCmdPreview.value = null
  }
)

function toggleAiCmd() {
  aiCmdOpen.value = !aiCmdOpen.value
  aiCmdError.value = ''
  aiCmdQuestion.value = ''
  if (!aiCmdOpen.value) aiCmdPreview.value = null
}

async function generateAiCommand() {
  if (!props.askAiCommand || aiCmdLoading.value) return
  const request = aiCmdPrompt.value.trim()
  if (!request) {
    aiCmdError.value = '请描述你想执行什么操作'
    return
  }
  aiCmdLoading.value = true
  aiCmdError.value = ''
  aiCmdQuestion.value = ''
  aiCmdPreview.value = null
  const targetId = props.node.id
  try {
    const { variables, workflowContext } = buildCommandAiContext(props.nodes, props.edges, props.node.id)
    const result = await props.askAiCommand({
      request,
      currentCommand: props.node.data.command || '',
      cwd: props.node.data.cwd || '',
      variables,
      workflowContext
    })
    if (props.node.id !== targetId) return
    if (result?.question) {
      aiCmdQuestion.value = result.question
      return
    }
    if (!result?.command) {
      aiCmdError.value = '模型没有生成有效命令'
      return
    }
    if (!String(props.node.data.command || '').trim()) {
      props.node.data.command = result.command
      markChanged()
      aiCmdPreview.value = { command: result.command, explanation: result.explanation || '', applied: true }
    } else {
      aiCmdPreview.value = { command: result.command, explanation: result.explanation || '', applied: false }
    }
  } catch (err) {
    if (props.node.id === targetId) {
      aiCmdError.value = String(err?.message ?? err).replace(/^Error invoking remote method '[^']+': (?:\w*Error: )?/, '')
    }
  } finally {
    aiCmdLoading.value = false
  }
}

function applyAiCommand(mode) {
  const cmd = aiCmdPreview.value?.command
  if (!cmd) return
  if (mode === 'append' && String(props.node.data.command || '').trim()) {
    props.node.data.command = props.node.data.command.replace(/\s+$/, '') + '\n' + cmd
  } else {
    props.node.data.command = cmd
  }
  markChanged()
  aiCmdPreview.value = null
  aiCmdOpen.value = false
}

function onAiPromptEnter(event) {
  if (event.isComposing || event.keyCode === 229 || event.shiftKey) return
  event.preventDefault()
  if (!event.repeat) void generateAiCommand()
}
</script>

<template>
  <aside class="wf-drawer" aria-label="节点属性配置">
    <div class="wf-drawer-head">
      <div class="wf-drawer-title">
        <span class="wf-node-icon" :style="{ '--wf-accent': accent }">
          <component :is="meta.icon" :size="15" />
        </span>
        <div>
          <strong>{{ meta.label }}</strong>
          <small>{{ node.id }}</small>
        </div>
      </div>
      <div class="wf-drawer-head-actions">
        <button
          v-if="nodeType !== 'start'"
          type="button"
          class="danger"
          title="删除此节点"
          @click="emit('delete-node', node.id)"
        >
          <Trash2 :size="15" />
        </button>
        <button type="button" title="收起属性面板" @click="emit('close')">
          <X :size="16" />
        </button>
      </div>
    </div>

    <div class="wf-drawer-body">
      <p class="wf-inspector-desc">{{ meta.description }}</p>

      <div class="wf-field">
        <label>节点名称</label>
        <input v-model="node.data.title" placeholder="节点显示名称" @input="markChanged" />
      </div>

      <!-- 1. 开始节点 -->
      <template v-if="nodeType === 'start'">
        <div class="wf-section-head">
          <span>输入参数</span>
          <button type="button" class="wf-btn-mini" @click="addStartVariable">
            <Plus :size="13" /> 添加参数
          </button>
        </div>
        <p v-if="!node.data.variables?.length" class="wf-muted-tip">
          还没有定义入口参数。添加后，点击「运行」时将展示为表单供填写。
        </p>
        <div
          v-for="(v, idx) in node.data.variables"
          :key="idx"
          class="wf-subcard"
        >
          <div class="wf-subcard-head">
            <strong>参数 {{ idx + 1 }}</strong>
            <button type="button" class="wf-icon-btn danger" @click="removeStartVariable(idx)">
              <Trash2 :size="13" />
            </button>
          </div>
          <div class="wf-grid-2">
            <div class="wf-field">
              <label>变量标识 (key)</label>
              <input v-model="v.key" placeholder="如 targetDir" @input="markChanged" />
            </div>
            <div class="wf-field">
              <label>显示名称</label>
              <input v-model="v.label" placeholder="如 目标目录" @input="markChanged" />
            </div>
          </div>
          <div class="wf-grid-2">
            <div class="wf-field">
              <label>参数类型</label>
              <select v-model="v.type" @change="markChanged">
                <option value="text">文本</option>
                <option value="number">数字</option>
                <option value="file">本地文件</option>
                <option value="path">远程路径</option>
                <option value="select">下拉选项</option>
              </select>
            </div>
            <div class="wf-field">
              <label>默认值</label>
              <input v-model="v.defaultValue" placeholder="可选" @input="markChanged" />
            </div>
          </div>
          <div v-if="v.type === 'select'" class="wf-field">
            <label>可选项（用逗号分隔）</label>
            <input
              :value="(v.options || []).join(', ')"
              placeholder="prod, staging, dev"
              @input="updateSelectOptions(v, $event.target.value)"
            />
          </div>
          <label class="wf-checkbox">
            <input v-model="v.required" type="checkbox" @change="markChanged" />
            <span>运行时必填</span>
          </label>
        </div>
      </template>

      <!-- 2. 结束节点 -->
      <template v-else-if="nodeType === 'end'">
        <div class="wf-section-head">
          <span>输出变量</span>
          <button type="button" class="wf-btn-mini" @click="addEndOutput">
            <Plus :size="13" /> 添加输出
          </button>
        </div>
        <div
          v-for="(out, idx) in node.data.outputs"
          :key="idx"
          class="wf-subcard"
        >
          <div class="wf-subcard-head">
            <strong>输出项 {{ idx + 1 }}</strong>
            <button type="button" class="wf-icon-btn danger" @click="removeEndOutput(idx)">
              <Trash2 :size="13" />
            </button>
          </div>
          <div class="wf-grid-2">
            <div class="wf-field">
              <label>字段名 (key)</label>
              <input v-model="out.key" placeholder="result" @input="markChanged" />
            </div>
            <div class="wf-field">
              <label>展示名称</label>
              <input v-model="out.label" placeholder="最终结果" @input="markChanged" />
            </div>
          </div>
          <div class="wf-field">
            <div class="wf-field-label-row">
              <label>值引用 / 模板</label>
              <VariablePicker
                :groups="upstreamGroups"
                @select="token => appendToken(out, 'valueTemplate', token)"
              />
            </div>
            <textarea
              v-model="out.valueTemplate"
              rows="2"
              placeholder="选择上游输出变量或输入文本"
              @input="markChanged"
            />
          </div>
        </div>
      </template>

      <!-- 3. 意图识别 -->
      <template v-else-if="nodeType === 'classifier'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>识别输入内容</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'input', token)"
            />
          </div>
          <textarea
            v-model="node.data.input"
            rows="3"
            placeholder="例如引用命令输出或用户输入 {{#start.task#}}"
            @input="markChanged"
          />
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>分类补充指令（可选）</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'instruction', token)"
            />
          </div>
          <textarea
            v-model="node.data.instruction"
            rows="2"
            placeholder="告诉模型更倾向于如何区分这些意图"
            @input="markChanged"
          />
        </div>
        <div class="wf-section-head">
          <span>意图分类（右侧对应独立连线出口）</span>
          <button type="button" class="wf-btn-mini" @click="addClassifierClass">
            <Plus :size="13" /> 添加分类
          </button>
        </div>
        <div
          v-for="(cls, idx) in node.data.classes"
          :key="cls.id"
          class="wf-subcard"
        >
          <div class="wf-subcard-head">
            <strong>分类 {{ idx + 1 }}</strong>
            <button
              v-if="node.data.classes.length > 1"
              type="button"
              class="wf-icon-btn danger"
              @click="removeClassifierClass(idx)"
            >
              <Trash2 :size="13" />
            </button>
          </div>
          <div class="wf-field">
            <label>意图名称</label>
            <input v-model="cls.name" placeholder="如：发布上线 / 故障排查" @input="markChanged" />
          </div>
          <div class="wf-field">
            <label>判断说明（帮助模型识别）</label>
            <input v-model="cls.description" placeholder="可选，描述命中该分类的特征" @input="markChanged" />
          </div>
        </div>
      </template>

      <!-- 4. 条件分支 -->
      <template v-else-if="nodeType === 'if_else'">
        <div class="wf-section-head">
          <span>条件分支（按顺序匹配，未命中则走 ELSE）</span>
          <button type="button" class="wf-btn-mini" @click="addIfBranch">
            <Plus :size="13" /> 添加分支
          </button>
        </div>
        <div
          v-for="(branch, bIdx) in node.data.branches"
          :key="branch.id"
          class="wf-subcard"
        >
          <div class="wf-subcard-head">
            <input
              v-model="branch.label"
              class="wf-inline-title"
              placeholder="分支名称"
              @input="markChanged"
            />
            <select v-model="branch.logic" class="wf-logic-select" @change="markChanged">
              <option value="and">AND (全部)</option>
              <option value="or">OR (任一)</option>
            </select>
            <button type="button" class="wf-icon-btn danger" @click="removeIfBranch(bIdx)">
              <Trash2 :size="13" />
            </button>
          </div>

          <div
            v-for="(cond, cIdx) in branch.conditions"
            :key="cIdx"
            class="wf-condition-row"
          >
            <div class="wf-field-label-row">
              <label>判断变量</label>
              <VariablePicker
                :groups="upstreamGroups"
                label="选变量"
                @select="token => appendToken(cond, 'variable', token, true)"
              />
            </div>
            <input v-model="cond.variable" placeholder="{{#step_1.exitCode#}}" @input="markChanged" />
            <div class="wf-grid-2">
              <select v-model="cond.operator" @change="markChanged">
                <option v-for="op in CONDITION_OPERATORS" :key="op.value" :value="op.value">
                  {{ op.label }}
                </option>
              </select>
              <input
                v-if="operatorNeedsValue(cond.operator)"
                v-model="cond.value"
                placeholder="比较值"
                @input="markChanged"
              />
            </div>
            <button
              v-if="branch.conditions.length > 1"
              type="button"
              class="wf-btn-mini danger"
              @click="removeCondition(branch, cIdx)"
            >
              删除条件
            </button>
          </div>
          <button type="button" class="wf-btn-mini" @click="addCondition(branch)">
            <Plus :size="12" /> 增加条件
          </button>
        </div>
      </template>

      <!-- 5. 上传文件 -->
      <template v-else-if="nodeType === 'upload'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>本地源文件</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'source', token)"
            />
          </div>
          <div class="inline">
            <input
              v-model="node.data.source"
              placeholder="本地文件绝对路径或引用开始入参"
              @input="markChanged"
            />
            <button type="button" title="选择本地文件" @click="pickUploadSource">
              <FolderOpen :size="15" />
            </button>
          </div>
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>远程目标路径</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'dest', token)"
            />
          </div>
          <input
            v-model="node.data.dest"
            placeholder="以 / 结尾保留原文件名，例如 /opt/apps/"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 6 & 7. 移动文件 / 解压归档 -->
      <template v-else-if="nodeType === 'move' || nodeType === 'extract'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>远程源路径</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'source', token)"
            />
          </div>
          <input
            v-model="node.data.source"
            placeholder="例如 /opt/apps/app.zip"
            @input="markChanged"
          />
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>{{ nodeType === 'extract' ? '远程解压目标目录' : '远程目标路径' }}</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'dest', token)"
            />
          </div>
          <input
            v-model="node.data.dest"
            :placeholder="nodeType === 'extract' ? '例如 /opt/apps' : '例如 /opt/apps/new-name'"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 8. 查看日志 -->
      <template v-else-if="nodeType === 'tail'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>远程日志路径</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'source', token)"
            />
          </div>
          <input
            v-model="node.data.source"
            placeholder="例如 /var/log/nginx/error.log"
            @input="markChanged"
          />
        </div>
        <div class="wf-field">
          <label>读取末尾行数（1 ~ 1000）</label>
          <input
            v-model.number="node.data.lines"
            type="number"
            min="1"
            max="1000"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 9. 自定义命令 -->
      <template v-else-if="nodeType === 'command'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>Shell 命令</label>
            <div class="wf-field-label-actions">
              <button
                v-if="askAiCommand"
                type="button"
                class="wf-ai-trigger"
                @click="toggleAiCmd"
              >
                <Sparkles :size="12" /> 问 AI
              </button>
              <VariablePicker
                :groups="upstreamGroups"
                @select="token => appendToken(node.data, 'command', token)"
              />
            </div>
          </div>
          <div v-if="aiCmdOpen" class="wf-ai-cmd-box">
            <textarea
              v-model="aiCmdPrompt"
              rows="2"
              :disabled="aiCmdLoading"
              placeholder="描述你想用命令做什么（例如：备份 /opt/app 后重启 nginx，支持引用上游变量）"
              @keydown.enter="onAiPromptEnter"
            />
            <div class="wf-ai-cmd-bar">
              <small>Enter 生成 · Shift+Enter 换行</small>
              <div class="wf-ai-cmd-actions">
                <button type="button" class="wf-btn-mini" :disabled="aiCmdLoading" @click="toggleAiCmd">
                  关闭
                </button>
                <button
                  type="button"
                  class="wf-btn-mini primary"
                  :disabled="aiCmdLoading || !aiCmdPrompt.trim()"
                  @click="generateAiCommand"
                >
                  <RefreshCw v-if="aiCmdLoading" :size="12" class="connection-spinner" />
                  {{ aiCmdLoading ? '生成中…' : '生成命令' }}
                </button>
              </div>
            </div>
            <p v-if="aiCmdQuestion" class="wf-ai-cmd-note">{{ aiCmdQuestion }}</p>
            <p v-if="aiCmdError" class="danger wf-ai-cmd-note">{{ aiCmdError }}</p>
            <div v-if="aiCmdPreview" class="wf-ai-cmd-preview">
              <p v-if="aiCmdPreview.explanation" class="wf-ai-cmd-note">
                {{ aiCmdPreview.applied ? '已填入：' : '' }}{{ aiCmdPreview.explanation }}
              </p>
              <template v-if="!aiCmdPreview.applied">
                <pre>{{ aiCmdPreview.command }}</pre>
                <div class="wf-ai-cmd-actions">
                  <button type="button" class="wf-btn-mini primary" @click="applyAiCommand('replace')">
                    替换原命令
                  </button>
                  <button type="button" class="wf-btn-mini" @click="applyAiCommand('append')">
                    追加到末尾
                  </button>
                  <button type="button" class="wf-btn-mini" @click="aiCmdPreview = null">
                    取消
                  </button>
                </div>
              </template>
            </div>
          </div>
          <textarea
            v-model="node.data.command"
            rows="5"
            class="wf-mono"
            spellcheck="false"
            placeholder="输入要在远程服务器执行的命令（支持多行）"
            @input="markChanged"
          />
        </div>
        <div class="wf-grid-2">
          <div class="wf-field">
            <div class="wf-field-label-row">
              <label>工作目录（可选）</label>
              <VariablePicker
                :groups="upstreamGroups"
                label="变量"
                @select="token => appendToken(node.data, 'cwd', token)"
              />
            </div>
            <input v-model="node.data.cwd" placeholder="默认终端登录目录" @input="markChanged" />
          </div>
          <div class="wf-field">
            <label>超时时间（秒）</label>
            <input
              v-model.number="node.data.timeoutSec"
              type="number"
              min="5"
              max="3600"
              @input="markChanged"
            />
          </div>
        </div>
      </template>

      <!-- 10. AI 分析 -->
      <template v-else-if="nodeType === 'llm'">
        <div class="wf-field">
          <label>指定模型（留空则用当前全局模型）</label>
          <select v-model="node.data.model" @change="markChanged">
            <option value="">跟随当前全局模型（{{ currentModel || '未配置' }}）</option>
            <option v-for="m in modelOptions" :key="m" :value="m">{{ m }}</option>
          </select>
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>系统提示词 (System)</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'systemPrompt', token)"
            />
          </div>
          <textarea v-model="node.data.systemPrompt" rows="3" @input="markChanged" />
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>用户提示词 (User)</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'userPrompt', token)"
            />
          </div>
          <textarea
            v-model="node.data.userPrompt"
            rows="5"
            placeholder="例如：请分析以下日志异常原因：\n{{#tail_1.output#}}"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 11. 延时等待 -->
      <template v-else-if="nodeType === 'delay'">
        <div class="wf-field">
          <label>等待时长（秒，1 ~ 3600）</label>
          <input
            v-model.number="node.data.seconds"
            type="number"
            min="1"
            max="3600"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 12. 人工确认 -->
      <template v-else-if="nodeType === 'approval'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>确认弹窗标题</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'title', token)"
            />
          </div>
          <input v-model="node.data.title" placeholder="人工确认" @input="markChanged" />
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>展示给操作者的核对信息</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'message', token)"
            />
          </div>
          <textarea
            v-model="node.data.message"
            rows="4"
            placeholder="例如：AI 建议执行以下操作，是否继续？"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 13. 文本模板 -->
      <template v-else-if="nodeType === 'template'">
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>模板内容</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'content', token)"
            />
          </div>
          <textarea
            v-model="node.data.content"
            rows="6"
            placeholder="支持自由拼接多个上游变量"
            @input="markChanged"
          />
        </div>
      </template>

      <!-- 14. HTTP 请求 -->
      <template v-else-if="nodeType === 'http'">
        <div class="wf-grid-2">
          <div class="wf-field">
            <label>请求方法</label>
            <select v-model="node.data.method" @change="markChanged">
              <option value="GET">GET</option>
              <option value="POST">POST</option>
              <option value="PUT">PUT</option>
              <option value="PATCH">PATCH</option>
              <option value="DELETE">DELETE</option>
              <option value="HEAD">HEAD</option>
            </select>
          </div>
          <div class="wf-field">
            <label>超时（秒）</label>
            <input
              v-model.number="node.data.timeoutSec"
              type="number"
              min="1"
              max="300"
              @input="markChanged"
            />
          </div>
        </div>
        <div class="wf-field">
          <div class="wf-field-label-row">
            <label>请求 URL</label>
            <VariablePicker
              :groups="upstreamGroups"
              @select="token => appendToken(node.data, 'url', token)"
            />
          </div>
          <input
            v-model="node.data.url"
            placeholder="https://example.com/health"
            @input="markChanged"
          />
        </div>
        <div class="wf-section-head">
          <span>请求头 (Headers)</span>
          <button type="button" class="wf-btn-mini" @click="addHeader">
            <Plus :size="13" /> 添加
          </button>
        </div>
        <div
          v-for="(h, idx) in node.data.headers || []"
          :key="idx"
          class="wf-header-row"
        >
          <input v-model="h.key" placeholder="Header 键" @input="markChanged" />
          <input v-model="h.value" placeholder="值（支持变量）" @input="markChanged" />
          <button type="button" class="wf-icon-btn danger" @click="removeHeader(idx)">
            <Trash2 :size="13" />
          </button>
        </div>
        <template v-if="!['GET', 'HEAD'].includes(node.data.method)">
          <div class="wf-field">
            <label>请求体类型</label>
            <select v-model="node.data.bodyType" @change="markChanged">
              <option value="none">无请求体</option>
              <option value="json">JSON</option>
              <option value="text">纯文本</option>
            </select>
          </div>
          <div v-if="node.data.bodyType !== 'none'" class="wf-field">
            <div class="wf-field-label-row">
              <label>请求体内容</label>
              <VariablePicker
                :groups="upstreamGroups"
                @select="token => appendToken(node.data, 'body', token)"
              />
            </div>
            <textarea
              v-model="node.data.body"
              rows="4"
              class="wf-mono"
              placeholder='{"msgtype":"text","text":{"content":"{{#llm_1.text#}}"}}'
              @input="markChanged"
            />
          </div>
        </template>
      </template>

      <div v-if="supportsContinueOnError" class="wf-field wf-onerror-box">
        <label class="wf-checkbox">
          <input v-model="node.data.continueOnError" type="checkbox" @change="markChanged" />
          <span>失败时继续往下游执行（供条件分支捕获异常）</span>
        </label>
      </div>

      <div v-if="outputFields.length" class="wf-outputs-ref">
        <strong>本节点输出字段（供下游引用）</strong>
        <div class="wf-outputs-chips">
          <span v-for="f in outputFields" :key="f.key" class="wf-chip">
            <code>{{ f.key }}</code>
            <small>{{ f.label }}</small>
          </span>
        </div>
      </div>
    </div>
  </aside>
</template>
