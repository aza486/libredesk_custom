<template>
  <Teleport :to="actionTarget || 'body'" :disabled="!actionTarget">
    <AIGenerateDialog :open="generateOpen" :embedded="isEditorFullscreen"
      :conversation-u-u-i-d="currentConversationUUID || ''" :draft-h-t-m-l="htmlContent"
      :draft-text="textContent" :editor-mode="messageType"
      @update:open="generateOpen = $event" @adopt="adoptGeneratedReply" />
    <AIStyleDialog :open="styleOpen" :embedded="isEditorFullscreen" :note="styleNote" :conversation-u-u-i-d="currentConversationUUID || ''" @update:open="styleOpen = $event" @adopt="adoptStyledReply" />
    <AIActionPanel
      :open="aiModalOpen"
      :embedded="isEditorFullscreen"
      :close-disabled="aiModalBusy"
      :title="isManualReason ? 'Feedback erstellen' : aiAction?.mode === 'adopt' ? 'KI-Antwort übernehmen' : 'Eigene Antwort verfassen'"
      :description="isManualReason
        ? 'Die tatsächlich gesendete Mitarbeiterantwort wird automatisch als Lernantwort übernommen. Hier ist keine weitere Antwort nötig. Ein leeres Feld entfernt den zusätzlichen Grund.'
        : aiAction?.mode === 'adopt'
        ? 'Der Vorschlag ersetzt den öffentlichen Antwortentwurf. Du kannst ihn vor dem Versand bearbeiten.'
        : 'Schreibe deine Antwort anschließend im vorhandenen Editor. Feedback wird erst nach bestätigtem Versand gespeichert.'"
      @update:open="aiModalOpen = $event"
      @close-auto-focus="restoreAiFocus"
    >
      <div
        v-if="!isManualReason"
        class="max-h-56 overflow-auto whitespace-pre-wrap break-words [overflow-wrap:anywhere] rounded-md border bg-muted p-3 text-sm"
        :aria-label="aiAction?.adaptedText !== undefined ? 'Angepasster KI-Antwortvorschlag' : 'Ursprünglicher KI-Antwortvorschlag'"
      >
        {{ aiAction?.adaptedText ?? aiAction?.note.suggestion }}
      </div>
      <template v-if="aiAction?.mode === 'own' || isManualReason">
        <label for="ai-feedback-reason" class="text-sm font-medium"
          >{{ isManualReason ? 'Was soll die KI beim nächsten Mal anders machen? (optional)' : 'Warum möchtest du anders antworten? (optional)' }}</label
        >
        <textarea
          id="ai-feedback-reason"
          v-model="aiReason"
          rows="4"
          class="w-full rounded-md border bg-background p-2 text-sm"
          :aria-invalid="aiReasonTooLong"
          :disabled="isManualReason && (aiModalBusy || manualReadOnly)"
          :placeholder="isManualReason ? 'Kurze Antwort und Entschuldigung' : undefined"
          aria-describedby="ai-feedback-limit"
        />
        <VoiceInput v-model="aiReason" :active="aiModalOpen" :context-key="currentConversationUUID || ''"
          :disabled="aiModalBusy || (isManualReason && manualReadOnly)"
          :max-bytes="isManualReason ? Infinity : 8000" :max-chars="isManualReason ? 2500 : Infinity" @busy="feedbackVoiceBusy = $event" />
        <p
          id="ai-feedback-limit"
          class="text-xs"
          :class="aiReasonTooLong ? 'text-destructive' : 'text-muted-foreground'"
        >
          {{ isManualReason ? `${manualReasonLength(aiReason)} / 2500 Zeichen` : `${aiReasonBytes} / 8000 UTF-8-Bytes` }}
        </p>
      </template>
      <p v-if="aiModalError" role="alert" class="text-sm text-destructive">{{ aiModalError }}</p>
      <template #footer>
        <Button variant="outline" :disabled="aiModalBusy" @click="aiModalOpen = false"
          >Abbrechen</Button
        >
        <Button
          :disabled="feedbackVoiceBusy || aiModalBusy || aiReasonTooLong || (isManualReason && manualReadOnly) || isSending"
          @click="continueAiReply"
          >{{ isManualReason ? (aiModalBusy ? (manualReadOnly ? 'Wird geladen …' : 'Wird gespeichert …') : 'Feedbackgrund speichern') : aiAction?.mode === 'adopt' ? 'KI-Antwort übernehmen' : 'Weiter zur Antwort' }}</Button
        >
      </template>
    </AIActionPanel>
  </Teleport>
  <div
    v-if="feedbackRecord || manualAnnotation"
    class="mx-2 mt-2 rounded-md border p-3 text-sm"
    role="status"
    aria-live="polite"
  >
    <p>{{ feedbackRecord ? feedbackStatus : 'Feedback für manuelle Antwort gespeichert' }}</p>
    <p v-if="!feedbackRecord" class="mt-1 text-muted-foreground">
      Dein Feedback wird mit deiner nächsten passenden öffentlichen Antwort verknüpft und nach erfolgreichem Versand zum Lernen verwendet. Private Notizen erzeugen kein Feedback.
    </p>
    <p v-if="feedbackRecord?.phase === 'composing'" class="mt-1 text-muted-foreground">
      Die nächste öffentliche Antwort wird mit der ursprünglichen Kundenmail verknüpft. Private
      Notizen erzeugen kein Feedback.
    </p>
    <Button
      v-if="feedbackRecord?.phase === 'composing'"
      size="sm"
      variant="ghost"
      @click="cancelFeedback"
      >Feedback abbrechen (Antwort behalten)</Button
    >
    <Button
      v-if="['error', 'uncertain', 'failed', 'waiting'].includes(feedbackRecord?.phase)"
      size="sm"
      variant="outline"
      class="mt-2"
      @click="retryFeedback"
      >{{
        feedbackRecord.deliveryConfirmed && feedbackRecord.phase === 'error'
          ? 'Feedback erneut speichern'
          : 'Versandstatus prüfen'
      }}</Button
    >
  </div>

  <AlertDialog :open="showContactEmailWarning" @update:open="showContactEmailWarning = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('replyBox.contactEmailMissing') }}</AlertDialogTitle>
        <AlertDialogDescription>
          {{
            $t('replyBox.contactEmailMissingDescription', {
              email: conversationStore.current?.contact?.email
            })
          }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction @click="processSend(true, true, deferredStatus)">{{
          $t('replyBox.sendAnyway')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <AlertDialog :open="showMissingTagsWarning" @update:open="showMissingTagsWarning = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('replyBox.missingTagsTitle') }}</AlertDialogTitle>
        <AlertDialogDescription>
          {{ $t('replyBox.missingTagsDescription') }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction @click="processSend(false, true, deferredStatus)">{{
          $t('replyBox.sendAnyway')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <div class="text-foreground bg-background">
    <p v-if="messageType !== 'private_note' && formRecipient?.managed" role="status" class="px-3 py-2 text-sm text-muted-foreground">
      {{ formRecipient.blocked ? 'Keine verlässliche Formularadresse verfügbar. Bitte die Empfänger selbst eintragen oder prüfen.' : 'Formularadresse als Vorschlag übernommen. Alle Empfänger können bearbeitet werden.' }}
    </p>
    <!-- Fullscreen editor -->
    <Dialog :open="isEditorFullscreen" @update:open="isEditorFullscreen = false">
      <DialogContent
        class="bg-card text-card-foreground p-0 gap-0 flex flex-col overflow-hidden top-0 left-0 translate-x-0 translate-y-0 w-full max-w-none h-[var(--visual-viewport-height,100dvh)] max-h-none rounded-none md:top-4 md:left-4 md:w-[calc(100%-2rem)] md:h-[calc(var(--visual-viewport-height,100dvh)-2rem)] md:rounded-lg lg:top-8 lg:left-8 lg:w-[calc(100%-4rem)] lg:h-[calc(var(--visual-viewport-height,100dvh)-4rem)]"
        :class="{ 'ai-generating': isGenerating }"
        :aria-describedby="undefined"
        @escapeKeyDown="handleEditorEscape"
        :hide-close-button="true"
      >
        <DialogTitle class="sr-only">{{ t('replyBox.expandedEditor') }}</DialogTitle>
        <ExpandedReplyLayout
          ref="expandedLayoutRef"
          v-if="isEditorFullscreen"
          :private-note="messageType === 'private_note'"
          :context-active="styleOpen || aiModalOpen || generateOpen"
          @context-target="actionTarget = $event"
          @restore="isEditorFullscreen = false"
          @history-target="emit('historyTarget', $event)"
        >
          <ReplyBoxContent
            v-if="isEditorFullscreen"
            ref="fullscreenContentRef"
            :isFullscreen="true"
            :hideFullscreenToggle="true"
            :outgoingTemplates="outgoingTemplates"
            v-model:selectedTemplateId="selectedTemplateId"
            :aiPrompts="aiPrompts"
            :isSending="isSending || isSignatureLoading"
            :isDraftLoading="isDraftLoading"
            :uploadingFiles="uploadingFiles"
            :uploadedFiles="mediaFiles"
            v-model:htmlContent="htmlContent"
            v-model:textContent="textContent"
            v-model:to="to"
            v-model:cc="cc"
            v-model:bcc="bcc"
            v-model:emailErrors="emailErrors"
            @recipientEdited="markRecipientEdited"
            v-model:messageType="messageType"
            v-model:showBcc="showBcc"
            v-model:mentions="mentions"
            @toggleFullscreen="isEditorFullscreen = !isEditorFullscreen"
            @send="processSend"
            @sendAndSetStatus="processSendAndSetStatus"
            @fileUpload="handleFileUpload"
        @templateAttachments="setMediaFiles($event)"
            @fileDelete="handleFileDelete"
            @filesDropped="uploadFiles"
            @aiPromptSelected="handleAiPromptSelected"
            :isGenerating="isGenerating"
            @generateReply="handleGenerateReply"
            class="min-h-0 min-w-0 flex-1"
          />
        </ExpandedReplyLayout>
      </DialogContent>
    </Dialog>

    <div v-if="isCramped && !isEditorFullscreen" class="p-2">
      <Button
        type="button"
        variant="outline"
        class="w-full h-11 justify-start font-normal min-w-0"
        :class="{ '!bg-private': messageType === 'private_note', 'ai-generating': isGenerating }"
        @click="isEditorFullscreen = true"
      >
        <Pencil class="shrink-0 text-muted-foreground" />
        <span v-if="draftPreview" class="truncate">{{ draftPreview }}</span>
        <span v-else class="truncate text-muted-foreground">
          {{
            messageType === 'private_note'
              ? $t('globals.terms.privateNote')
              : $t('globals.terms.reply')
          }}
        </span>
        <span
          v-if="attachmentCount"
          class="ml-auto flex shrink-0 items-center gap-1 text-xs text-muted-foreground"
        >
          <Paperclip class="w-3.5 h-3.5" />
          {{ attachmentCount }}
        </span>
      </Button>
    </div>

    <!-- Main Editor non-fullscreen -->
    <div
      class="bg-background text-card-foreground box m-2 px-2 pt-2 flex flex-col relative"
      :class="{ '!bg-private': messageType === 'private_note', 'ai-generating': isGenerating }"
      v-if="!isCramped && !isEditorFullscreen"
    >
      <ReplyBoxContent
        ref="replyBoxContentRef"
        :isFullscreen="false"
        :aiPrompts="aiPrompts"
        :isSending="isSending || isSignatureLoading"
        :isDraftLoading="isDraftLoading"
        :uploadingFiles="uploadingFiles"
        :uploadedFiles="mediaFiles"
        :outgoingTemplates="outgoingTemplates"
        v-model:selectedTemplateId="selectedTemplateId"
        v-model:htmlContent="htmlContent"
        v-model:textContent="textContent"
        v-model:to="to"
        v-model:cc="cc"
        v-model:bcc="bcc"
        v-model:emailErrors="emailErrors"
            @recipientEdited="markRecipientEdited"
        v-model:messageType="messageType"
        v-model:showBcc="showBcc"
        v-model:mentions="mentions"
        @toggleFullscreen="isEditorFullscreen = !isEditorFullscreen"
        @send="processSend"
        @sendAndSetStatus="processSendAndSetStatus"
        @fileUpload="handleFileUpload"
        @templateAttachments="setMediaFiles($event)"
        @fileDelete="handleFileDelete"
        @filesDropped="uploadFiles"
        @aiPromptSelected="handleAiPromptSelected"
        :isGenerating="isGenerating"
        @generateReply="handleGenerateReply"
      />
    </div>
  </div>
</template>

<script setup>
import { useEventListener } from '@vueuse/core'
import { mentionInputsFromHTML } from '@main/components/editor/mentionItems'
import { ref, watch, computed, shallowRef, toRaw, nextTick, onMounted, onUnmounted } from 'vue'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { useUserStore } from '@main/stores/user'
import { useReplySignature } from '@main/composables/useReplySignature'
import { useFormRecipient } from '@main/composables/useFormRecipient'
import { useDraftManager } from '@main/composables/useDraftManager'
import api from '@main/api'
import { useI18n } from 'vue-i18n'
import { useConversationStore } from '@main/stores/conversation'
import { useInboxStore } from '@main/stores/inbox'
import { useAiPromptStore } from '@main/stores/aiPrompt'
import { useNotificationStore } from '@main/stores/notification'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import {
  Dialog,
  DialogContent,
  DialogTitle,
} from '@shared-ui/components/ui/dialog'
import { Button } from '@shared-ui/components/ui/button'
import { Pencil, Paperclip } from 'lucide-vue-next'
import { useVisualViewportHeight } from '@main/composables/useVisualViewportHeight'
import { useIsComposerCramped } from '@main/composables/useIsComposerCramped'
import { useEmitter } from '@main/composables/useEmitter'
import { useFileUpload } from '@main/composables/useFileUpload'
import { hasInlineImage, hasPendingInlineUpload } from '@main/composables/useInlineImageUpload'
import AIStyleDialog from './AIStyleDialog.vue'
import AIGenerateDialog from './AIGenerateDialog.vue'
import VoiceInput from '@main/components/voice/VoiceInput.vue'
import AIActionPanel from './AIActionPanel.vue'
import { sourceAlreadyAnswered } from '@main/utils/ai-style'
import ExpandedReplyLayout from './ExpandedReplyLayout.vue'
import ReplyBoxContent from '@/features/conversation/ReplyBoxContent.vue'
import { createAIFeedback } from '@main/utils/ai-feedback'
import {
  feedbackReasonBytes,
  manualReasonLength,
  readManualReviewNote,
  isOriginalCustomerMessage,
  suggestionToHTML
} from '@main/utils/ai-note'
import { UserTypeAgent } from '@/constants/user'

const emit = defineEmits(['historyTarget'])
const { t } = useI18n()
const conversationStore = useConversationStore()
const isStoredInternal = computed(() => conversationStore.current?.contact_id === 0 && conversationStore.current?.custom_attributes?.internal === true)
const notificationStore = useNotificationStore()
const inboxStore = useInboxStore()
const emitter = useEmitter()
const userStore = useUserStore()
const isCramped = useIsComposerCramped()
useVisualViewportHeight()

// Setup file upload composable
const {
  uploadingFiles,
  handleFileUpload,
  handleFileDelete,
  uploadFiles,
  mediaFiles,
  clearMediaFiles,
  setMediaFiles
} = useFileUpload({
  linkedModel: 'messages'
})

const messageType = ref('reply')
let messageTypeVersion = 0
watch(messageType, () => { messageTypeVersion++ }, { flush: 'sync' })
const currentConversationUUID = computed(() => conversationStore.current?.uuid || null)
watch(
  currentConversationUUID,
  async (uuid, prevUuid) => {
    if (prevUuid) conversationStore.setSelectedDraftType(prevUuid, messageType.value)
    if (!uuid) {
      messageType.value = 'reply'
      return
    }
    messageType.value = conversationStore.resolveDraftType(uuid)
    const selectionVersion = messageTypeVersion
    // Prefetch may still be in flight on first load; re-resolve once drafts land.
    await conversationStore.draftsReady
    // Preserve a mode explicitly selected while the initial prefetch was pending.
    if (uuid !== currentConversationUUID.value || selectionVersion !== messageTypeVersion) return
    messageType.value = conversationStore.resolveDraftType(uuid)
  },
  { immediate: true }
)

// Setup draft management composable, keyed per conversation and message type.
const {
  htmlContent,
  outgoingSignature,
  replyRecipients,
  hasStoredDraft,
  aiResponse: draftAIResponse,
  textContent,
  isLoading: isDraftLoading,
  clearDraft,
  loadedAttachments,
  loadedMacroActions,
  loadedMacroID
} = useDraftManager(currentConversationUUID, messageType, mediaFiles)

const aiResponse = draftAIResponse || ref(null)
const styleOpen = ref(false)
const styleNote = ref(null)
const adoptStyledReply = ({ note, text }) => openReply({ aiNote: note, mode: 'adopt', adaptedText: text })
// Rest of existing state
const isEditorFullscreen = ref(false)
const isSending = ref(false)
const isGenerating = ref(false)
const to = ref('')
const cc = ref('')
const bcc = ref('')
const { state: formRecipient, reset: resetFormRecipients, markEdited: markRecipientEdited } = useFormRecipient(
  computed(() => conversationStore.current), [to, cc, bcc],
  async (uuid) => (await api.getConversation(uuid)).data.data.reply_recipient,
  { draft: replyRecipients }
)

const showBcc = ref(false)
watch(bcc, value => { if (value) showBcc.value = true })
const emailErrors = ref([])

// Outgoing email templates available for this reply.
const outgoingTemplates = ref([])
const signatureMetadataLoading = ref(true)
const isSignatureLoading = computed(() => signatureMetadataLoading.value &&
  messageType.value === 'reply' && conversationStore.current?.inbox_channel === 'email')
const selectedTemplateId = useReplySignature({
  conversation: computed(() => conversationStore.current),
  inboxes: computed(() => inboxStore.inboxes),
  templates: outgoingTemplates,
  messageType,
  isLoading: computed(() => isDraftLoading.value || isSignatureLoading.value),
  selection: outgoingSignature,
  hasStoredDraft,
  htmlContent,
  attachments: mediaFiles
})

const aiPromptStore = useAiPromptStore()
const aiPrompts = computed(() => aiPromptStore.prompts)
const replyBoxContentRef = ref(null)
const showContactEmailWarning = ref(false)
const showMissingTagsWarning = ref(false)
const deferredStatus = ref(null)
const mentions = ref([])

const feedback = createAIFeedback({
  api,
  drafts: conversationStore,
  userID: () => userStore.userID
})
const feedbackRecord = computed(() => feedback.records[currentConversationUUID.value])
const generateOpen = ref(false)
const feedbackVoiceBusy = ref(false)
const aiModalOpen = ref(false)
const aiAction = ref(null)
const aiReason = ref('')
const aiModalError = ref('')
const aiModalBusy = ref(false)
const isManualReason = computed(() => aiAction.value?.mode === 'manual')
const manualReadOnly = ref(false)
const aiReasonTooLong = computed(() => isManualReason.value ? manualReasonLength(aiReason.value) > 2500 : aiReasonBytes.value > 8000)
const aiReasonBytes = computed(() => feedbackReasonBytes(aiReason.value))
const fullscreenContentRef = ref(null)
const expandedLayoutRef = ref(null)
const actionTarget = shallowRef(null)
watch([styleOpen, aiModalOpen, generateOpen, isEditorFullscreen], () => {
  if (isEditorFullscreen.value && (styleOpen.value || aiModalOpen.value || generateOpen.value)) {
    expandedLayoutRef.value?.showHistory()
  }
}, { flush: 'post' })
watch(aiModalOpen, async (open, wasOpen) => {
  if (open || !wasOpen || !isEditorFullscreen.value) return
  const restoreFocus = !focusAfterModal
  focusAfterModal = false
  await nextTick()
  if (restoreFocus) aiPreviousFocus?.focus?.()
})
let aiPreviousFocus = null
let focusAfterModal = false
let pollTimer = null
let pollGeneration = 0
const pollCount = ref(0)
const feedbackStatus = computed(
  () =>
    ({
      composing: 'Eigene Antwort: optionales Feedback vorgemerkt',
      waiting:
        pollCount.value >= 40
          ? 'Versand noch nicht bestätigt. Du kannst den Status erneut prüfen.'
          : 'Antwort wird versendet',
      uncertain:
        'Die Annahme der Antwort ist noch unklar. Bitte den Versandstatus prüfen; nicht erneut senden.',
      saving: 'Versand bestätigt, Feedback wird gespeichert',
      saved: 'Feedback gespeichert',
      error:
        'Feedback konnte nicht gespeichert werden. Die Begründung bleibt erhalten; die Antwort wird nicht erneut versendet.',
      failed: 'Nachrichtenversand fehlgeschlagen. Es wurde kein Feedback gespeichert.'
    })[feedbackRecord.value?.phase]
)
const focusReply = async (uuid) => {
  messageType.value = 'reply'
  isEditorFullscreen.value ||= isCramped.value
  await nextTick()
  for (let count = 0; isDraftLoading.value && count < 150; count++)
    await new Promise((resolve) => setTimeout(resolve, 20))
  if (uuid !== currentConversationUUID.value || isDraftLoading.value) return false
  await nextTick()
  expandedLayoutRef.value?.showReply()
  await nextTick()
  ;(fullscreenContentRef.value || replyBoxContentRef.value)?.focus()
  return true
}
const restoreAiFocus = (event) => {
  event.preventDefault()
  if (!focusAfterModal) aiPreviousFocus?.focus?.()
  focusAfterModal = false
}
const manualReasonData = (response, action) => {
  const data = response?.data?.data
  if (!data || data.note_uuid !== action.note.noteUUID || data.original_message_uuid !== action.note.originalUUID ||
      data.conversation_uuid !== action.uuid || data.agent_id !== userStore.userID ||
      typeof data.editable !== 'boolean' || (data.feedback_reason !== null && typeof data.feedback_reason !== 'string'))
    throw new Error('Invalid annotation response')
  return data
}
// Component-local, server-confirmed annotation; never persisted in browser storage.
const manualAnnotationData = ref(null)
const manualAnnotation = computed(() => {
  const data = manualAnnotationData.value
  return data?.conversation_uuid === currentConversationUUID.value && data.agent_id === userStore.userID &&
    (!aiResponse.value || aiResponse.value.source_message_uuid === data.original_message_uuid) ? data : null
})
let manualGeneration = 0
const manualReads = new Map()
const invalidateManualAnnotation = () => {
  manualGeneration++
  manualReads.clear()
  manualAnnotationData.value = null
}
const readManualReason = (action) => {
  const key = `${action.uuid}:${userStore.userID}:${action.note.noteUUID}`
  if (!manualReads.has(key)) {
    const request = api.getManualReviewReason(action.uuid, action.note.noteUUID)
    manualReads.set(key, request)
    request.finally(() => {
      if (manualReads.get(key) === request) manualReads.delete(key)
    }).catch(() => {})
  }
  return manualReads.get(key)
}
const acceptManualAnnotation = (data) => {
  manualAnnotationData.value = data.editable && data.feedback_reason?.trim() ? data : null
}
const refreshManualAnnotation = async () => {
  invalidateManualAnnotation()
  const generation = manualGeneration
  const uuid = currentConversationUUID.value
  if (!uuid || !userStore.can('messages:write') || conversationStore.current?.inbox_channel !== 'email') return
  const rows = conversationStore.messages.data?.getAllPagesMessages(uuid) || conversationStore.conversationMessages || []
  const notes = new Map()
  for (const row of rows) {
    const note = readManualReviewNote(row)
    if (note) notes.set(note.originalUUID, note)
  }
  const action = toRaw(aiAction.value)
  if (aiModalOpen.value && action?.mode === 'manual') notes.set(action.note.originalUUID, action.note)
  else if (manualKnownNote?.uuid === uuid) notes.set(manualKnownNote.note.originalUUID, manualKnownNote.note)
  const annotations = []
  await Promise.all([...notes.values()].map(async (note) => {
    const candidate = { uuid, note }
    try {
      const response = await readManualReason(candidate)
      if (generation !== manualGeneration) return
      const data = manualReasonData(response, candidate)
      if (data.editable && data.feedback_reason?.trim()) annotations.push(data)
      if (action?.mode === 'manual' && aiModalOpen.value && toRaw(aiAction.value) === action && note.noteUUID === action.note.noteUUID) {
        if (!action.loaded) {
          aiReason.value = data.feedback_reason ?? ''
          manualReadOnly.value = !data.editable
          action.loaded = true
        }
        if (!data.editable) {
          manualReadOnly.value = true
          aiModalError.value = manualLockedMessage
        }
      }
    } catch {
      if (generation === manualGeneration && action?.mode === 'manual' && note.noteUUID === action.note.noteUUID && toRaw(aiAction.value) === action && aiModalOpen.value) {
        manualReadOnly.value = true
        aiModalError.value = 'Der Feedbackgrund konnte nicht geladen werden. Bitte den Dialog erneut öffnen.'
      }
    }
  }))
  // Never choose arbitrarily between multiple sources, even if a response is inconsistent.
  if (generation === manualGeneration && annotations.length === 1) acceptManualAnnotation(annotations[0])
}
let manualKnownNote = null
const manualLockedMessage = 'Die Anfrage wurde bereits beantwortet oder eine neuere Kundenmail ist eingegangen. Der Feedbackgrund kann nicht mehr geändert werden.'
const openReply = async ({ aiNote, manualReviewNote, mode, content, adaptedText } = {}) => {
  const uuid = currentConversationUUID.value
  if (manualReviewNote) {
    if (aiModalBusy.value || isSending.value || !userStore.can('messages:write') || conversationStore.current?.inbox_channel !== 'email') return
    const action = { uuid, note: manualReviewNote, mode: 'manual' }
    manualKnownNote = action
    const generation = manualGeneration
    aiPreviousFocus = document.activeElement
    aiAction.value = action
    aiReason.value = ''
    aiModalError.value = ''
    manualReadOnly.value = true
    aiModalOpen.value = true
    aiModalBusy.value = true
    try {
      const response = await readManualReason(action)
      if (toRaw(aiAction.value) !== action || !aiModalOpen.value || currentConversationUUID.value !== uuid || generation !== manualGeneration) return
      const data = manualReasonData(response, action)
      acceptManualAnnotation(data)
      action.loaded = true
      aiReason.value = data.feedback_reason ?? ''
      manualReadOnly.value = !data.editable
      if (!data.editable) aiModalError.value = manualLockedMessage
    } catch {
      if (toRaw(aiAction.value) === action) aiModalError.value = 'Der Feedbackgrund konnte nicht geladen werden. Bitte den Dialog erneut öffnen.'
    } finally {
      if (toRaw(aiAction.value) === action) {
        aiModalBusy.value = false
        await nextTick()
        if (aiModalOpen.value && !manualReadOnly.value) document.getElementById('ai-feedback-reason')?.focus()
      }
    }
    return
  }
  if (aiNote) {
    if (
      aiModalBusy.value ||
      isSending.value ||
      isGenerating.value ||
      isDraftLoading.value ||
      !userStore.can('messages:write') ||
      conversationStore.current?.inbox_channel !== 'email'
    )
      return
    if (feedbackRecord.value && !['composing', 'saved'].includes(feedbackRecord.value.phase)) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: 'Bitte zuerst das ausstehende Feedback abschließen.'
      })
      return
    }
    try {
      const original = (await api.getConversationMessage(uuid, aiNote.originalUUID))?.data?.data
      if (uuid !== currentConversationUUID.value) return
      if (!isOriginalCustomerMessage(original, uuid, aiNote.originalUUID))
        throw new Error('Die ursprüngliche Kundenmail ist nicht eindeutig zugeordnet.')
      if (mode === 'style') {
        aiPreviousFocus = document.activeElement
        if (sourceAlreadyAnswered(conversationStore.messages.data?.getAllPagesMessages(uuid) || conversationStore.conversationMessages || [], aiNote.originalUUID)) throw new Error('Bereits beantwortet')
        styleNote.value = aiNote
        styleOpen.value = true
        return
      }
      if (adaptedText === undefined) aiPreviousFocus = document.activeElement
      aiAction.value = { uuid, note: aiNote, mode, adaptedText }
      aiReason.value =
        feedbackRecord.value?.phase === 'composing' &&
        feedbackRecord.value.originalUUID === aiNote.originalUUID
          ? feedbackRecord.value.reason
          : ''
      aiModalError.value = ''
      aiModalOpen.value = true
    } catch {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: 'Die ursprüngliche Kundenmail konnte nicht sicher geprüft werden.'
      })
    }
    return
  }
  if ((await focusReply(uuid)) && typeof content === 'string') htmlContent.value = content
}
const continueAiReply = async () => {
  if (aiModalBusy.value || aiReasonTooLong.value || (isManualReason.value && manualReadOnly.value)) return
  const action = toRaw(aiAction.value)
  if (!action || action.uuid !== currentConversationUUID.value) return
  aiModalBusy.value = true
  try {
    if (action.mode === 'manual') {
      invalidateManualAnnotation()
      const generation = manualGeneration
      try {
        const response = aiReason.value.trim()
          ? await api.saveManualReviewReason(action.uuid, action.note.noteUUID, { feedback_reason: aiReason.value })
          : await api.deleteManualReviewReason(action.uuid, action.note.noteUUID)
        if (toRaw(aiAction.value) !== action || !aiModalOpen.value || action.uuid !== currentConversationUUID.value) return
        const data = manualReasonData(response, action)
        if (generation === manualGeneration) acceptManualAnnotation(data)
        else await refreshManualAnnotation()
        if (toRaw(aiAction.value) !== action || action.uuid !== currentConversationUUID.value) return
        aiModalOpen.value = false
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: 'Feedbackgrund gespeichert' })
      } catch (error) {
        if (toRaw(aiAction.value) !== action || action.uuid !== currentConversationUUID.value) return
        if (error?.response?.status === 409) {
          manualReadOnly.value = true
          aiModalError.value = manualLockedMessage
        } else aiModalError.value = 'Der Feedbackgrund konnte nicht gespeichert werden. Bitte erneut versuchen.'
      }
      return
    }
    if (action.mode === 'own') await feedback.arm(action.uuid, action.note, aiReason.value)
    else await feedback.cancel(action.uuid)
    if (action.uuid !== currentConversationUUID.value) return
    focusAfterModal = true
    aiModalOpen.value = false
    if (await focusReply(action.uuid)) {
      aiResponse.value = { response_source: action.mode === 'own' ? 'human' : action.adaptedText !== undefined ? 'ai_adapted' : 'ai', source_message_uuid: action.note.originalUUID, note_uuid: action.note.noteUUID }
      if (action.mode === 'adopt') htmlContent.value = suggestionToHTML(action.adaptedText ?? action.note.suggestion)
    }
  } catch {
    aiModalError.value =
      'Die Feedback-Vormerkung konnte nicht sicher gespeichert werden. Bitte erneut versuchen.'
  } finally {
    if (toRaw(aiAction.value) === action) aiModalBusy.value = false
  }
}
const cancelFeedback = async () => {
  try {
    await feedback.cancel(currentConversationUUID.value)
  } catch {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: 'Abbruch konnte nicht gespeichert werden.'
    })
  }
}
const retryFeedback = async () => {
  const uuid = currentConversationUUID.value
  await feedback.check(uuid, true)
  if (
    uuid === currentConversationUUID.value &&
    ['waiting', 'uncertain'].includes(feedback.records[uuid]?.phase)
  ) {
    stopPolling()
    pollCount.value = 0
    pollFeedback(uuid)
  }
}
const stopPolling = () => {
  pollGeneration++
  clearTimeout(pollTimer)
  pollTimer = null
}
const pollFeedback = async (uuid, generation = pollGeneration) => {
  if (
    generation !== pollGeneration ||
    uuid !== currentConversationUUID.value ||
    pollCount.value >= 40
  )
    return
  pollCount.value++
  await feedback.check(uuid)
  if (
    generation === pollGeneration &&
    uuid === currentConversationUUID.value &&
    ['waiting', 'uncertain'].includes(feedback.records[uuid]?.phase) &&
    pollCount.value < 40
  ) {
    pollTimer = setTimeout(() => pollFeedback(uuid, generation), 3000)
  }
}
watch(
  currentConversationUUID,
  async (uuid) => {
    stopPolling()
    aiModalOpen.value = false
    generateOpen.value = false
    styleOpen.value = false
    styleNote.value = null
    aiReason.value = ''
    aiAction.value = null
    aiModalBusy.value = false
    pollCount.value = 0
    await conversationStore.draftsReady
    if (uuid && uuid === currentConversationUUID.value) {
      feedback.hydrate(uuid)
      pollFeedback(uuid)
    }
  },
  { immediate: true }
)
watch(
  () => conversationStore.messages.version,
  () => {
    if (currentConversationUUID.value) feedback.check(currentConversationUUID.value)
  }
)
watch(
  [currentConversationUUID, () => userStore.userID, () => conversationStore.messages.version],
  ([uuid, userID], previous = []) => {
    if (uuid !== previous[0] || userID !== previous[1]) manualKnownNote = null
    refreshManualAnnotation()
  },
  { immediate: true }
)
onUnmounted(() => {
  invalidateManualAnnotation()
  stopPolling()
  aiAction.value = null
  aiModalOpen.value = false
})
watch(
  () => userStore.userID,
  () => {
    stopPolling()
    feedback.reset()
    aiModalOpen.value = false
    generateOpen.value = false
    styleOpen.value = false
    styleNote.value = null
    aiReason.value = ''
    aiAction.value = null
    aiModalBusy.value = false
  }
)

defineExpose({ openReply })

aiPromptStore.fetchPrompts()

const runAiGeneration = async (requestFn) => {
  if (isGenerating.value) return
  const uuid = currentConversationUUID.value
  if (!uuid) return
  isGenerating.value = true
  try {
    const resp = await requestFn(uuid)
    if (uuid !== currentConversationUUID.value) return
    htmlContent.value = resp.data.data || ''
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isGenerating.value = false
  }
}

const handleAiPromptSelected = (key) =>
  runAiGeneration(() => api.aiCompletion({ prompt_key: key, content: htmlContent.value }))

const handleGenerateReply = () => { generateOpen.value = true }
const adoptGeneratedReply = ({ html, uuid, resultHTML, editorMode }) => {
  // Dialog has checked the snapshot; only the current editor's content is changed.
  if (uuid !== currentConversationUUID.value || editorMode !== messageType.value || html !== htmlContent.value) return
  htmlContent.value = resultHTML
}
const handleEditorEscape = (event) => {
  if (generateOpen.value || styleOpen.value || aiModalOpen.value) {
    event.preventDefault()
    if (generateOpen.value) generateOpen.value = false
    else if (styleOpen.value) styleOpen.value = false
    else if (!aiModalBusy.value) aiModalOpen.value = false
    return
  }
  isEditorFullscreen.value = false
}

// Copilot's "Insert into reply" replaces the draft with its answer (already HTML from the panel),
// forcing reply mode so a private note in progress does not silently receive customer-facing text.
const handleCopilotInsertReply = (html) => {
  if (!html) return
  if (messageType.value === 'private_note') messageType.value = 'reply'
  htmlContent.value = html
}

onUnmounted(() => {
  emitter.off(EMITTER_EVENTS.COPILOT_INSERT_REPLY, handleCopilotInsertReply)
})

/**
 * Returns true if the editor has text content.
 */
const hasTextContent = computed(() => {
  return textContent.value.trim().length > 0
})

const draftPreview = computed(() => textContent.value.trim())

const attachmentCount = computed(() => mediaFiles.value.length + uploadingFiles.value.length)

const processSend = async (
  skipContactEmailCheck = false,
  skipMissingTagsCheck = false,
  statusToSet = null
) => {
  if (isSending.value || isSignatureLoading.value) return
  let hasMessageSendingErrored = false
  isEditorFullscreen.value = false

  const html = htmlContent.value
  if (hasPendingInlineUpload(html)) return
  const hasContent = hasTextContent.value || hasInlineImage(html) || mediaFiles.value.length > 0
  const convUUID = conversationStore.current.uuid
  const sendingAgentID = userStore.userID
  const isPrivate = messageType.value === 'private_note'
  const macroForSend = JSON.parse(
    JSON.stringify(conversationStore.getMacro(MACRO_CONTEXT.REPLY) || {})
  )

  const currentInbox = inboxStore.inboxes.find((i) => i.id === conversationStore.current.inbox_id)
  if (
    !isPrivate &&
    !skipMissingTagsCheck &&
    currentInbox?.prompt_tags_on_reply &&
    !(conversationStore.current.tags?.length > 0)
  ) {
    deferredStatus.value = statusToSet
    showMissingTagsWarning.value = true
    return
  }

  if (!isPrivate && conversationStore.current.inbox_channel === 'email' && !isStoredInternal.value) {
    // Require at least one recipient in `to`.
    if (!to.value.trim()) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: t('replyBox.toRequired')
      })
      return
    }

    // Warn if the contact's email is not in any recipient field.
    if (!skipContactEmailCheck && !formRecipient.value?.managed) {
      const contactEmail = conversationStore.current.contact?.email?.toLowerCase()
      if (contactEmail) {
        const allRecipients = [to.value, cc.value, bcc.value].join(',').toLowerCase()
        if (
          !allRecipients
            .split(',')
            .map((e) => e.trim())
            .includes(contactEmail)
        ) {
          deferredStatus.value = statusToSet
          showContactEmailWarning.value = true
          return
        }
      }
    }
  }
  let tempUUID

  // Add pending message to cache for instant display.
  if (hasContent) {
    const savedContent = htmlContent.value
    const savedProvenance = !isPrivate && aiResponse.value &&
      (aiResponse.value.response_source !== 'human' || feedbackRecord.value?.phase === 'composing')
      ? { ...aiResponse.value } : null
    const savedAttachmentIDs = mediaFiles.value.map((file) => file.id)
    const savedMentions = isPrivate ? mentionInputsFromHTML(savedContent) : []
    const savedTemplateID = selectedTemplateId.value
    const author = {
      id: userStore.userID,
      first_name: userStore.firstName,
      last_name: userStore.lastName,
      avatar_url: userStore.avatar,
      type: 'agent'
    }
    const parsedTo =
      !isPrivate && !isStoredInternal.value && to.value
        ? to.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const parsedCC =
      !isPrivate && !isStoredInternal.value && cc.value
        ? cc.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const parsedBCC =
      !isPrivate && !isStoredInternal.value && bcc.value
        ? bcc.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const meta = savedProvenance ? { ai_response: savedProvenance } : {}
    if (parsedTo.length) meta.to = parsedTo
    if (parsedCC.length) meta.cc = parsedCC
    if (parsedBCC.length) meta.bcc = parsedBCC

    tempUUID = conversationStore.addPendingMessage(
      convUUID,
      savedContent,
      isPrivate,
      author,
      mediaFiles.value,
      textContent.value,
      meta,
      !isPrivate && isStoredInternal.value
    )

    let feedbackOriginalUUID = null
    if (!isPrivate && feedbackRecord.value?.phase === 'composing') {
      isSending.value = true
      try {
        feedbackOriginalUUID = await feedback.prepare(convUUID, tempUUID)
      } catch {
        conversationStore.removePendingMessage(convUUID, tempUUID)
        isSending.value = false
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: 'Feedback konnte nicht vorgemerkt werden. Die Antwort wurde nicht versendet.'
        })
        return
      }
    }
    if (sendingAgentID !== userStore.userID) {
      conversationStore.removePendingMessage(convUUID, tempUUID)
      isSending.value = false
      return
    }
    // Clear editor immediately.
    if (convUUID === currentConversationUUID.value) htmlContent.value = ''

    try {
      isSending.value = true
      const response = await api.sendMessage(convUUID, {
        sender_type: UserTypeAgent,
        private: isPrivate,
        message: savedContent,
        attachments: savedAttachmentIDs,
        mentions: isPrivate ? savedMentions : [],
        cc: parsedCC,
        bcc: parsedBCC,
        to: parsedTo,
        ...(!isPrivate && !isStoredInternal.value ? { recipients_confirmed: true } : {}),
        echo_id: isPrivate ? '' : tempUUID,
        template_id: isPrivate || isStoredInternal.value ? null : savedTemplateID,
        ...(savedProvenance && (savedProvenance.response_source !== 'human' || feedbackOriginalUUID) ? { ai_response: savedProvenance } : {}),
        ...(feedbackOriginalUUID ? { ai_feedback_original_message_uuid: feedbackOriginalUUID } : {})
      })

      if (sendingAgentID !== userStore.userID) {
        isSending.value = false
        return
      }
      if (feedbackOriginalUUID) {
        try {
          await feedback.queued(convUUID, response?.data?.data)
        } catch {
          // The message was already accepted. Never route feedback persistence
          // failures through the send error handler or restore the sent draft.
          if (feedback.records[convUUID]) feedback.records[convUUID].phase = 'uncertain'
        }
        pollCount.value = 0
        if (convUUID === currentConversationUUID.value) {
          stopPolling()
          pollFeedback(convUUID)
        }
      }

      // Private notes are sent immediately so replace immediately.
      if ((isPrivate || isStoredInternal.value) && response?.data?.data) {
        conversationStore.replacePendingMessage(convUUID, tempUUID, response.data.data)
      }

      await conversationStore.refreshCurrentConversation(convUUID).catch(() => {})
      notificationStore.markAssignmentAsReadForConversation(convUUID)
    } catch (error) {
      hasMessageSendingErrored = true
      // Remove pending message and restore editor content.
      conversationStore.removePendingMessage(convUUID, tempUUID)
      if (feedbackOriginalUUID) {
        await feedback.uncertain(convUUID).catch(() => {})
        // A lost HTTP response is not proof that the queue rejected the reply.
        // Keep the intent for status recovery and never restore a resendable draft.
      } else if (convUUID === currentConversationUUID.value) htmlContent.value = savedContent
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  // Apply macro actions if any.
  if (!hasMessageSendingErrored) {
    const macroID = macroForSend.id
    const macroActions = macroForSend.actions || []
    if (macroID > 0) {
      try {
        await api.applyMacro(convUUID, macroID, macroActions)
      } catch (error) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: handleHTTPError(error).message
        })
      }
    }
  }

  // Clear state on success.
  if (!hasMessageSendingErrored) {
    clearDraft(convUUID, isPrivate ? 'private_note' : 'reply')
    if (!isPrivate && convUUID === currentConversationUUID.value) resetFormRecipients()
    if (!isPrivate && convUUID === currentConversationUUID.value) refreshReplySignatures()
    if (convUUID === currentConversationUUID.value) {
      conversationStore.resetMacro(MACRO_CONTEXT.REPLY)
      clearMediaFiles()
      emailErrors.value = []
      mentions.value = []
      if (statusToSet) conversationStore.updateStatus(statusToSet)
    }
  }
  isSending.value = false
}

let templatesRequest = 0
const loadOutgoingTemplates = async () => {
  const request = ++templatesRequest
  try {
    const response = await api.getOutgoingTemplates()
    if (request !== templatesRequest) return
    outgoingTemplates.value = response?.data?.data || []
  } catch (error) {
    if (request !== templatesRequest) return

    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
}

let signatureRefresh = 0
const refreshReplySignatures = async () => {
  if (!currentConversationUUID.value) return
  const refresh = ++signatureRefresh
  signatureMetadataLoading.value = true
  try {
    await Promise.all([loadOutgoingTemplates(), inboxStore.fetchInboxes(true)])
  } finally {
    if (refresh === signatureRefresh) signatureMetadataLoading.value = false
  }
}
watch(currentConversationUUID, refreshReplySignatures, { immediate: true })
useEventListener(window, 'focus', refreshReplySignatures)

onMounted(() => {
  emitter.on(EMITTER_EVENTS.COPILOT_INSERT_REPLY, handleCopilotInsertReply)
})

const processSendAndSetStatus = (status) => processSend(false, false, status)

/**
 * Watches for changes in the conversation's macro id and update message content.
 */
watch(
  () => conversationStore.getMacro('reply').id,
  (newId) => {
    // No macro set.
    if (!newId) return

    // If macro has message content, set it in the editor.
    if (conversationStore.getMacro('reply').message_content) {
      htmlContent.value = conversationStore.getMacro('reply').message_content
    }
  },
  { deep: true }
)

// Reset first so a loaded draft never inherits the previous conversation's macro (drafts store no message_content).
watch(
  [loadedMacroID, loadedMacroActions],
  ([id, actions]) => {
    conversationStore.resetMacro(MACRO_CONTEXT.REPLY)
    if (id > 0)
      conversationStore.setMacro({ id, actions: [...toRaw(actions)] }, MACRO_CONTEXT.REPLY)
    else if (actions.length)
      conversationStore.setMacroActions([...toRaw(actions)], MACRO_CONTEXT.REPLY)
  },
  { deep: true }
)

/**
 * Watch for loaded attachments from draft and restore them to mediaFiles.
 */
watch(
  loadedAttachments,
  (attachments) => {
    setMediaFiles([...attachments])
  },
  { deep: true }
)

// Initialize to, cc, and bcc fields with the current conversation's values.
watch(
  () => conversationStore.currentCC,
  (newVal) => {
    if (!formRecipient.value?.managed) cc.value = newVal?.join(', ') || ''
  },
  { deep: true, immediate: true }
)

watch(
  () => conversationStore.currentTo,
  (newVal) => {
    if (!formRecipient.value?.managed) to.value = newVal?.join(', ') || ''
  },
  { immediate: true }
)

watch(
  () => conversationStore.currentBCC,
  (newVal) => {
    const newBcc = newVal?.join(', ') || ''
    if (!formRecipient.value?.managed) bcc.value = newBcc
    // Only show BCC field if it has content
    if (newBcc.length > 0) {
      showBcc.value = true
    }
  },
  { deep: true, immediate: true }
)

// Media files and macro state are restored per draft by the draft manager; resetting here would race ahead of the save and drop them.
watch(
  () => conversationStore.current?.uuid,
  () => {
    setTimeout(() => {
      replyBoxContentRef.value?.focus()
    }, 100)
  }
)
</script>

<style scoped>
/* While the AI drafts a reply, a point of light orbits the reply box: a bright
   comet head that fades to a transparent tail, with its glow travelling along. */
@property --ai-angle {
  syntax: '<angle>';
  initial-value: 0deg;
  inherits: false;
}

.ai-generating {
  box-shadow: 0 6px 22px -10px hsl(var(--primary) / 0.28);
}

.ai-generating::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  padding: 1.5px;
  background: conic-gradient(
    from var(--ai-angle),
    hsl(var(--primary)) 0deg,
    hsl(var(--primary) / 0) 90deg,
    hsl(var(--primary) / 0) 180deg,
    hsl(var(--primary)) 180deg,
    hsl(var(--primary) / 0) 270deg,
    hsl(var(--primary) / 0) 360deg
  );
  filter: drop-shadow(0 0 5px hsl(var(--primary) / 0.5));
  -webkit-mask:
    linear-gradient(#000 0 0) content-box,
    linear-gradient(#000 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  animation: ai-border-spin 2.4s linear infinite;
  pointer-events: none;
  z-index: 20;
}

@keyframes ai-border-spin {
  to {
    --ai-angle: 360deg;
  }
}

@media (prefers-reduced-motion: reduce) {
  /* Steady even glow so the active state stays legible without motion. */
  .ai-generating {
    box-shadow: 0 0 0 1.5px hsl(var(--primary) / 0.4);
  }
  .ai-generating::after {
    display: none;
  }
}
</style>
