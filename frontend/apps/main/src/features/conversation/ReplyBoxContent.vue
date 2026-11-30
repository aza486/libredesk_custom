<template>
  <!-- Set fixed width only when not in fullscreen. -->
  <div class="flex min-h-0 min-w-0 flex-col h-full" :class="{ 'max-h-[600px]': !isFullscreen }">
    <div
      class="flex min-h-0 min-w-0 flex-1 flex-col"
      :class="{ 'overflow-y-auto overscroll-contain': isFullscreen }"
    >
      <!-- Message type toggle -->
      <div
        class="flex shrink-0 justify-between items-center"
        :class="{ 'mb-4': !isFullscreen, 'border-b border-border pb-4': isFullscreen }"
      >
        <div class="flex items-center min-w-0 flex-wrap gap-y-1">
          <Tabs v-model="messageType" class="rounded-md border">
            <TabsList class="bg-muted p-1 rounded-md" :class="{ 'h-auto': isFullscreen }">
              <TabsTrigger
                value="reply"
                class="px-3 py-1 max-md:py-2.5 rounded-md transition-colors duration-200"
                :class="{ 'bg-background text-foreground': messageType === 'reply' }"
              >
                {{
                  isStoredInternal ? t('conversation.internalMessage') : t('globals.terms.reply')
                }}
              </TabsTrigger>
              <TabsTrigger
                value="private_note"
                class="px-3 py-1 max-md:py-2.5 rounded-md transition-colors duration-200"
                :class="{ 'bg-background text-foreground': messageType === 'private_note' }"
              >
                {{ $t('globals.terms.privateNote') }}
              </TabsTrigger>
            </TabsList>
          </Tabs>
          <MessageTemplatesMenu
            :conversationUUID="conversationStore.current?.uuid"
            :is-fullscreen="isFullscreen"
            :disabled="isDraftLoading || isSending"
            :attachments="uploadedFiles"
            :html-content="htmlContent"
            :draft-type="messageType"
            :apply-template="applyTemplate"
            @capture-selection="editorRef?.captureTemplateSelection()"
            @insert="editorRef?.insertTemplate($event)"
          />
        </div>
        <Button
          v-if="!hideFullscreenToggle"
          :aria-label="isFullscreen ? t('replyBox.restoreEditor') : t('replyBox.expandedEditor')"
          class="text-muted-foreground max-md:h-11 max-md:w-11 max-md:p-0"
          variant="ghost"
          @click="toggleFullscreen"
        >
          <component :is="isFullscreen ? Minimize2 : Maximize2" />
        </Button>
      </div>

      <!-- To, CC, and BCC fields -->
      <div v-if="conversationStore.current.inbox_channel === 'email' && !isStoredInternal" class="shrink-0">
        <div
          :class="['space-y-3', isFullscreen ? 'p-4 border-b border-border' : 'mb-4']"
          v-if="messageType === 'reply'"
        >
          <div class="flex items-center space-x-2">
            <label class="w-12 shrink-0 text-sm font-medium text-muted-foreground">TO:</label>
            <Input
              type="text"
              :placeholder="t('replyBox.emailAddresess')"
              v-model="to"
              @input="emit('recipientEdited', 'to')"
              class="min-w-0 flex-1 px-3 py-2 text-sm border rounded-md focus:ring-2 focus:ring-ring"
              @blur="validateEmails"
            />
          </div>
          <div class="flex items-center space-x-2">
            <label class="w-12 shrink-0 text-sm font-medium text-muted-foreground">CC:</label>
            <Input
              type="text"
              :placeholder="t('replyBox.emailAddresess')"
              v-model="cc"
              @input="emit('recipientEdited', 'cc')"
              class="min-w-0 flex-1 px-3 py-2 text-sm border rounded-md focus:ring-2 focus:ring-ring"
              @blur="validateEmails"
            />
            <Button
              size="sm"
              @click="toggleBcc"
              class="text-sm bg-secondary text-secondary-foreground hover:bg-secondary/80"
            >
              {{ showBcc ? $t('replyBox.removeBCC') : $t('replyBox.bcc') }}
            </Button>
          </div>
          <div v-if="showBcc" class="flex items-center space-x-2">
            <label class="w-12 shrink-0 text-sm font-medium text-muted-foreground">BCC:</label>
            <Input
              type="text"
              :placeholder="t('replyBox.emailAddresess')"
              v-model="bcc"
              @input="emit('recipientEdited', 'bcc')"
              class="min-w-0 flex-1 px-3 py-2 text-sm border rounded-md focus:ring-2 focus:ring-ring"
              @blur="validateEmails"
            />
          </div>
        </div>

        <!-- email errors -->
        <div
          v-if="emailErrors.length > 0"
          class="mb-4 break-words [overflow-wrap:anywhere] px-2 py-1 bg-destructive/10 border border-destructive text-destructive rounded-md"
        >
          <p v-for="error in emailErrors" :key="error" class="text-sm">{{ error }}</p>
        </div>
      </div>

      <!-- Main tiptap editor -->
      <div class="min-h-0 min-w-0 flex-1 flex flex-col overflow-hidden" :class="{ '!min-h-32': isFullscreen }">
        <Editor
          ref="editorRef"
          v-model:htmlContent="htmlContent"
          v-model:textContent="textContent"
          :message-type="messageType"
          :placeholder="isCramped ? t('globals.terms.typeMessage') : t('editor.hint.full')"
          :aiPrompts="aiPrompts"
          :insertContent="insertContent"
          :autoFocus="true"
          :disabled="isDraftLoading"
          :enableMentions="messageType === 'private_note'"
          :enableInlineImages="conversationStore.current.inbox_channel === 'email'"
          :getSuggestions="getSuggestions"
          @aiPromptSelected="handleAiPromptSelected"
          @send="handleSend"
          @mentionsChanged="handleMentionsChanged"
          @filesDropped="handleFilesDropped"
        />
      </div>

      <!-- Macro preview -->
      <MacroActionsPreview
        v-if="conversationStore.getMacro(MACRO_CONTEXT.REPLY)?.actions?.length > 0"
        :actions="conversationStore.getMacro(MACRO_CONTEXT.REPLY).actions"
        :onRemove="(action) => conversationStore.removeMacroAction(action, MACRO_CONTEXT.REPLY)"
        class="mt-2"
        :class="{ 'shrink-0 max-h-24 overflow-auto': isFullscreen }"
      />

      <!-- Attachments preview -->
      <ReplyBoxAttachmentPreview
        :attachments="uploadedFiles"
        :uploadingFiles="uploadingFiles"
        :onDelete="handleOnFileDelete"
        v-if="uploadedFiles.length > 0 || uploadingFiles.length > 0"
        class="mt-2"
        :class="{ 'shrink-0 max-h-24 overflow-auto': isFullscreen }"
      />
    </div>

    <!-- Editor menu bar with send button -->
    <ReplyBoxMenuBar
      class="mt-1 shrink-0"
      :isFullscreen="isFullscreen"
      :handleFileUpload="handleFileUpload"
      :isSending="isSending"
      :enableSend="enableSend"
      :handleSend="handleSend"
      :handleSendAndSetStatus="handleSendAndSetStatus"
      :isGenerating="isGenerating"
      :showGenerateReply="messageType !== 'private_note' && !isStoredInternal"
      :outgoingTemplates="props.outgoingTemplates"
      v-model:selectedTemplateId="selectedTemplateId"
      :showTemplateSelector="messageType === 'reply' && !isStoredInternal"
      :storeInternally="isStoredInternal && messageType === 'reply'"
      @emojiSelect="handleEmojiSelect"
      @generateReply="$emit('generateReply')"
    />
  </div>
</template>

<script setup>
import { useEmployeeFavoritesStore } from '@/stores/employeeFavorites'
import { ref, computed, nextTick, watch } from 'vue'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { Maximize2, Minimize2 } from 'lucide-vue-next'
import Editor from '@main/components/editor/ConversationEditor.vue'
import { hasInlineImage, hasPendingInlineUpload } from '@main/composables/useInlineImageUpload'
import { useConversationStore } from '@main/stores/conversation'
import { useIsComposerCramped } from '@main/composables/useIsComposerCramped'
import { Input } from '@shared-ui/components/ui/input'
import { Button } from '@shared-ui/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import { useEmitter } from '@main/composables/useEmitter'
import ReplyBoxAttachmentPreview from '@/features/conversation/message/attachment/ReplyBoxAttachmentPreview.vue'
import MacroActionsPreview from '@/features/conversation/MacroActionsPreview.vue'
import ReplyBoxMenuBar from '@/features/conversation/ReplyBoxMenuBar.vue'
import MessageTemplatesMenu from '@/features/message-templates/MessageTemplatesMenu.vue'
import { useI18n } from 'vue-i18n'
import { validateEmail } from '@shared-ui/utils/string'
import { useMacroStore } from '@main/stores/macro'
import { useUsersStore } from '@main/stores/users'

const isStoredInternal = computed(() => conversationStore.current?.contact_id === 0 && conversationStore.current?.custom_attributes?.internal === true)
const messageType = defineModel('messageType', { default: 'reply' })
const to = defineModel('to', { default: '' })
const cc = defineModel('cc', { default: '' })
const bcc = defineModel('bcc', { default: '' })
const showBcc = defineModel('showBcc', { default: false })
const emailErrors = defineModel('emailErrors', { default: () => [] })
const htmlContent = defineModel('htmlContent', { default: '' })
const textContent = defineModel('textContent', { default: '' })
const mentions = defineModel('mentions', { default: () => [] })
const macroStore = useMacroStore()
const usersStore = useUsersStore()
const favoritesStore = useEmployeeFavoritesStore()
const selectedTemplateId = defineModel('selectedTemplateId', { default: null })

// Get suggestions for the mention dropdown
const getSuggestions = async (query) => {
  // Only show suggestions in private note mode
  if (messageType.value !== 'private_note') {
    return []
  }

  await usersStore.fetchUsers()

  const q = query.toLowerCase()

  const favoriteAgents = favoritesStore.favoriteAgents

  const users = usersStore.users
    .filter((u) => u.enabled && u.type !== 'ai_assistant')
    .filter((u) => `${u.first_name} ${u.last_name}`.toLowerCase().includes(q))
    .map((u) => ({
      id: u.id,
      type: 'agent',
      label: `${u.first_name} ${u.last_name}`.trim(),
      avatar_url: u.avatar_url,
      favorite: favoriteAgents.includes(String(u.id))
    }))

  users.sort((a, b) => {
    const aFav = favoriteAgents.includes(String(a.id))

    const bFav = favoriteAgents.includes(String(b.id))

    if (aFav && !bFav) return -1
    if (!aFav && bFav) return 1

    return a.label.localeCompare(b.label)
  })

  return users.slice(0, 25)
}

// Handle mentions changed from editor
const handleMentionsChanged = (newMentions) => {
  mentions.value = newMentions
}

const props = defineProps({
  hideFullscreenToggle: Boolean,
  isFullscreen: {
    type: Boolean,
    default: false
  },
  aiPrompts: {
    type: Array,
    required: true
  },
  isSending: {
    type: Boolean,
    required: true
  },
  uploadingFiles: {
    type: Array,
    required: true
  },
  uploadedFiles: {
    type: Array,
    required: false,
    default: () => []
  },
  isDraftLoading: {
    type: Boolean,
    required: false,
    default: false
  },
  isGenerating: {
    type: Boolean,
    default: false
  },
  outgoingTemplates: {
    type: Array,
    default: () => []
  }
})

const emit = defineEmits([
  'toggleFullscreen',
  'recipientEdited',
  'send',
  'sendAndSetStatus',
  'fileUpload',
  'templateAttachments',
  'inlineImageUpload',
  'fileDelete',
  'filesDropped',
  'aiPromptSelected',
  'generateReply'
])

const conversationStore = useConversationStore()
const isCramped = useIsComposerCramped()
const emitter = useEmitter()
const { t } = useI18n()
const insertContent = ref(null)
const editorRef = ref(null)
const applyTemplate = (result) => {
  if (props.isDraftLoading || props.isSending || !editorRef.value) return false
  const before = htmlContent.value
  try {
    if (result.content && !editorRef.value.insertTemplate(result.content)) return false
    emit('templateAttachments', result.attachments)
    editorRef.value.focus()
    return true
  } catch {
    htmlContent.value = before
    return false
  }
}

const toggleBcc = async () => {
  showBcc.value = !showBcc.value
  await nextTick()
  // If hiding BCC field, clear the content and validate email bcc so it doesn't show errors.
  if (!showBcc.value) {
    bcc.value = ''
    emit('recipientEdited', 'bcc')
    await nextTick()
    validateEmails()
  }
}

const toggleFullscreen = () => {
  emit('toggleFullscreen')
}

const enableSend = computed(() => {
  const html = htmlContent.value
  return (
    !hasPendingInlineUpload(html) &&
    (textContent.value.trim().length > 0 ||
      hasInlineImage(html) ||
      conversationStore.getMacro('reply')?.actions?.length > 0 ||
      props.uploadedFiles.length > 0) &&
    emailErrors.value.length === 0 &&
    !props.uploadingFiles.length &&
    !props.isDraftLoading
  )
})

/**
 * Validates email addresses in To, CC, and BCC fields.
 * Populates `emailErrors` with invalid emails grouped by field.
 */
const validateEmails = async () => {
  emailErrors.value = []
  await nextTick()

  const fields = ['to', 'cc', 'bcc']
  const values = { to: to.value, cc: cc.value, bcc: bcc.value }

  fields.forEach((field) => {
    const invalid = values[field]
      .split(',')
      .map((e) => e.trim())
      .filter((e) => e && !validateEmail(e))

    if (invalid.length)
      emailErrors.value.push(`${t('replyBox.invalidEmailsIn')} '${field}': ${invalid.join(', ')}`)
  })
}

const validateBeforeSend = async () => {
  await validateEmails()
  if (emailErrors.value.length > 0) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: t('globals.messages.correctEmailErrors')
    })
    return false
  }
  return true
}

/**
 * Send the reply or private note
 */
const handleSend = async () => {
  if (!(await validateBeforeSend())) return
  emit('send')
}

/**
 * Send the reply or private note and set conversation status
 */
const handleSendAndSetStatus = async (status) => {
  if (!(await validateBeforeSend())) return
  emit('sendAndSetStatus', status)
}

const handleFileUpload = (event) => {
  emit('fileUpload', event)
}

const handleFilesDropped = (files) => {
  emit('filesDropped', files)
}

const handleOnFileDelete = (uuid) => {
  emit('fileDelete', uuid)
}

const handleEmojiSelect = (emoji) => {
  insertContent.value = undefined
  // Force reactivity so the user can select the same emoji multiple times
  nextTick(() => (insertContent.value = emoji))
}

const handleAiPromptSelected = (key) => {
  emit('aiPromptSelected', key)
}

// Watch and update macro view based on message type this filters our macros.
watch(
  messageType,
  (newType) => {
    if (newType === 'reply') {
      macroStore.setCurrentView('replying')
    } else if (newType === 'private_note') {
      macroStore.setCurrentView('adding_private_note')
    }
    // Focus editor on tab change
    setTimeout(() => {
      editorRef.value?.focus()
    }, 50)
  },
  { immediate: true }
)

// Expose focus method for parent components
const focus = () => {
  editorRef.value?.focus()
}
defineExpose({ focus })
</script>
