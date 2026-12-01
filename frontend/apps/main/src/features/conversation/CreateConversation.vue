<template>
  <div>
    <Dialog v-model:open="dialogOpen">
      <DialogContent class="max-w-5xl h-[90vh] flex flex-col" >
        <DialogHeader>
            <div class="flex gap-2 mb-4">
              <Button
                type="button"
                variant="outline"
                :class="conversationMode === 'external' ? 'border-primary' : ''"
                @click="conversationMode = 'external'"
              >
                Kunden-Ticket
              </Button>

              <Button
                type="button"
                variant="outline"
                :class="conversationMode === 'internal' ? 'border-primary' : ''"
                @click="conversationMode = 'internal'"
              >
                Internes Ticket
              </Button>
            </div>
          <DialogTitle>
            {{ $t('conversation.newConversation') }}
          </DialogTitle>
          <DialogDescription />
        </DialogHeader>

        <form @submit="createConversation" novalidate class="flex flex-col flex-1 overflow-hidden">
          <!-- Form Fields Section -->
          <div class="space-y-4 pb-2 flex-shrink-0">
           <div class="space-y-2">
            <div v-if="conversationMode === 'external'">
              <FormField name="contact_email">
                <FormItem class="relative">
                  <FormLabel>{{ $t('globals.terms.email') }}</FormLabel>
                  <FormControl>
                    <Input
                      ref="emailInputRef"
                      type="email"
                      :placeholder="t('conversation.searchContact')"
                      v-model="emailQuery"
                      @input="handleSearchContacts"
                      @keydown="handleSearchKeydown"
                      autocomplete="off"
                    />
                  </FormControl>
                  <FormMessage />

                  <div
                    v-if="searchResults.length"
                    class="absolute w-full z-50 mt-1 rounded-md border bg-popover p-1 text-popover-foreground shadow-md"
                  >
                    <ul class="max-h-60 overflow-y-auto" role="listbox">
                      <li
                        v-for="(contact, index) in searchResults"
                        :key="contact.email"
                        @click="selectContact(contact)"
                        role="option"
                        :aria-selected="index === highlightedIndex"
                        class="relative flex cursor-pointer select-none items-center rounded-sm px-2 py-1.5 text-sm outline-none transition-colors duration-200"
                        :class="
                          index === highlightedIndex
                            ? 'bg-accent text-accent-foreground'
                            : 'hover:bg-accent hover:text-accent-foreground'
                        "
                      >
                        <div>
                          <p class="font-medium">
                            {{ contact.first_name }} {{ contact.last_name }}
                          </p>
                          <p class="text-xs text-muted-foreground">{{ contact.email }}</p>
                          <div
                            v-if="contact.external_user_id"
                            class="flex items-center gap-1 text-xs text-muted-foreground"
                          >
                            <IdCard :size="12" class="flex-shrink-0" />
                            <span class="truncate">{{ contact.external_user_id }}</span>
                          </div>
                        </div>
                      </li>
                    </ul>
                  </div>
                </FormItem>
              </FormField>
            </div>
              

              <!-- Name Group -->
              <div v-if="conversationMode === 'external'" class="grid grid-cols-2 gap-4">
                <FormField v-slot="{ componentField }" name="first_name">
                  <FormItem>
                    <FormLabel>{{ $t('globals.terms.firstName') }}</FormLabel>
                    <FormControl>
                      <Input
                        type="text"
                        placeholder=""
                        v-bind="componentField"
                        :disabled="!!selectedContact"
                        required
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>

                <FormField v-slot="{ componentField }" name="last_name">
                  <FormItem>
                    <FormLabel>{{ $t('globals.terms.lastName') }}</FormLabel>
                    <FormControl>
                      <Input
                        type="text"
                        placeholder=""
                        v-bind="componentField"
                        :disabled="!!selectedContact"
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>
              </div>

              <div v-if="conversationMode === 'internal' && !hasTeam && !hasAgent" class="text-xs text-muted-foreground">
                Bitte Team oder Mitarbeiter auswählen.
              </div>

              <!-- Assignment Group -->
              <div class="grid grid-cols-2 gap-4">
                <!-- Set assigned team -->
                <FormField v-slot="{ componentField }" name="team_id">
                  <FormItem>
                    <FormLabel>
                      {{ $t('actions.assignTeam') }}

                      <template v-if="conversationMode === 'internal'">
                        <span v-if="hasTeam"> ✓ </span>
                        <span v-else-if="hasAgent">
                          ({{ $t('globals.terms.optional') }})
                        </span>
                        <span v-else>*</span>
                      </template>

                      <template v-else>
                        ({{ $t('globals.terms.optional') }})
                      </template>
                    </FormLabel>
                    <FormControl>
                      <SelectComboBox
                        v-bind="componentField"
                        :items="[
                          { value: 'none', label: t('globals.terms.none') },
                          ...teamStore.options
                        ]"
                        :placeholder="t('placeholders.selectTeam')"
                        type="team"
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>

                <!-- Set assigned agents -->
                <FormField v-if="conversationMode === 'external'" v-slot="{ componentField }" name="agent_id">
                  <FormItem>
                    <FormLabel>
                      {{ $t('actions.assignAgent') }} ({{ $t('globals.terms.optional') }})
                    </FormLabel>
                    <FormControl>
                      <SelectComboBox
                        v-bind="componentField"
                        :items="[
                          { value: 'none', label: t('globals.terms.none') },
                          ...uStore.options
                        ]"
                        :placeholder="t('placeholders.selectAgent')"
                        type="user"
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>

                <div v-else>
                  <FormLabel>
                    {{ $t('actions.assignAgent') }}

                    <template v-if="conversationMode === 'internal'">
                      <span v-if="hasAgent"> ✓ </span>
                      <span v-else-if="hasTeam">({{ $t('globals.terms.optional') }})</span>
                      <span v-else>*</span>
                    </template>

                    <template v-else>({{ $t('globals.terms.optional') }})</template>
                  </FormLabel>
                  <UserMultiSelect
                    :model-value="selectedInternalAssignees"
                    @update:modelValue="updateInternalAssignees"
                    :allow-all="conversationMode === 'internal' && userStore.can('conversations:update_user_assignee')"
                    :all-items="internalAllOptions"
                    :items="uStore.options"
                    placeholder="Mitarbeiter hinzufügen"
                  />
                </div>
              </div>
            </div>
          </div>

              <!-- Subject and Inbox Group -->
              <div 
                class="grid grid-cols-2 gap-4">
                <FormField v-slot="{ componentField }" name="subject">
                  <FormItem>
                    <FormLabel>{{ $t('globals.terms.subject') }}</FormLabel>
                    <FormControl>
                      <Input type="text" placeholder="" v-bind="componentField" />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>
              <div v-if="conversationMode === 'external'">
                <FormField v-slot="{ componentField }" name="inbox_id">
                  <FormItem>
                    <FormLabel>{{ $t('globals.terms.inbox') }}</FormLabel>
                    <FormControl>
                      <Select v-bind="componentField">
                        <SelectTrigger>
                          <SelectValue :placeholder="t('placeholders.selectInbox')" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem
                              v-for="option in inboxStore.emailOptions"
                              :key="option.value"
                              :value="option.value"
                            >
                              {{ option.label }}
                            </SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                </FormField>
              </div>
            </div>



          <!-- Message Editor Section -->
          <div class="flex-1 flex flex-col min-h-0 mt-4">
            <FormField v-slot="{ componentField }" name="content">
              <FormItem class="flex flex-col h-full">
                <FormLabel>{{ $t('globals.terms.message') }}</FormLabel>
                <FormControl class="flex-1 flex flex-col min-h-0">
                  <div class="flex flex-col h-full">
                    <Editor
                      v-model:htmlContent="componentField.modelValue"
                      @update:htmlContent="(value) => componentField.onChange(value)"
                      :placeholder="isCramped ? t('globals.terms.typeMessage') : t('editor.hint.newLineCtrlK')"
                      :insertContent="insertContent"
                      :autoFocus="false"
                      :enableInlineImages="true"
                      class="w-full flex-1 overflow-y-auto p-2 box min-h-0"
                      @send="createConversation"
                      @filesDropped="uploadFiles"
                    />

                    <MacroActionsPreview
                      v-if="
                        conversationStore.getMacro(MACRO_CONTEXT.NEW_CONVERSATION).actions?.length >
                        0
                      "
                      :actions="
                        conversationStore.getMacro(MACRO_CONTEXT.NEW_CONVERSATION)?.actions || []
                      "
                      :onRemove="
                        (action) =>
                          conversationStore.removeMacroAction(
                            action,
                            MACRO_CONTEXT.NEW_CONVERSATION
                          )
                      "
                      class="mt-2 flex-shrink-0"
                    />

                    <ReplyBoxAttachmentPreview
                      :attachments="mediaFiles"
                      :uploadingFiles="uploadingFiles"
                      :onDelete="handleFileDelete"
                      v-if="mediaFiles.length > 0 || uploadingFiles.length > 0"
                      class="mt-2 flex-shrink-0"
                    />
                  </div>
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
          </div>

          <DialogFooter class="mt-4 pt-2 flex items-center !justify-between w-full flex-shrink-0">
            <ReplyBoxMenuBar
              :handleFileUpload="handleFileUpload"
              @emojiSelect="handleEmojiSelect"
              :showSendButton="false"
              :showGenerateReply="false"
            />
            <Button type="submit" :disabled="isDisabled" :isLoading="loading">
              {{ $t('globals.messages.submit') }}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  </div>
</template>

<script setup>
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
  DialogDescription
} from '@shared-ui/components/ui/dialog'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage
} from '@shared-ui/components/ui/form'
import { z } from 'zod'
import { ref, watch, onUnmounted, nextTick, onMounted, computed } from 'vue'
import ReplyBoxAttachmentPreview from '@/features/conversation/message/attachment/ReplyBoxAttachmentPreview.vue'
import { useConversationStore } from '../../stores/conversation'
import MacroActionsPreview from '@/features/conversation/MacroActionsPreview.vue'
import ReplyBoxMenuBar from '@/features/conversation/ReplyBoxMenuBar.vue'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { useEmitter } from '@main/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useInboxStore } from '@main/stores/inbox'
import { useUsersStore } from '@main/stores/users'
import { useUserStore } from '@main/stores/user'
import { useTeamStore } from '@main/stores/team'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { useI18n } from 'vue-i18n'
import { useFileUpload } from '@/composables/useFileUpload'
import Editor from '@/components/editor/ConversationEditor.vue'
import { useMacroStore } from '@/stores/macro'
import SelectComboBox from '@/components/combobox/SelectCombobox.vue'
import UserMultiSelect from '@/components/combobox/UserMultiSelect.vue'
import { UserTypeAgent } from '@/constants/user'
import { IdCard } from 'lucide-vue-next'
import api from '@/api'
import { hasPendingInlineUpload } from '@main/composables/useInlineImageUpload'
import { useIsComposerCramped } from '@main/composables/useIsComposerCramped'

const dialogOpen = defineModel({
  required: false,
  default: () => false
})

const inboxStore = useInboxStore()
const { t } = useI18n()
const uStore = useUsersStore()
const userStore = useUserStore()
const teamStore = useTeamStore()
const emitter = useEmitter()
const isCramped = useIsComposerCramped()
const loading = ref(false)
const searchResults = ref([])
const emailQuery = ref('')
const conversationStore = useConversationStore()
const macroStore = useMacroStore()
let timeoutId = null
let previousMacroView = ''
const insertContent = ref('')
const selectedContact = ref(null)
const emailInputRef = ref(null)
const conversationMode = ref('external')
watch(conversationMode, async (mode, _, onCleanup) => {
  let stale = false
  onCleanup(() => { stale = true })
  internalAllOptions.value = []
  if (mode !== 'internal' || !userStore.can('conversations:update_user_assignee')) return
  try {
    const response = await api.getUsersCompact('internal-assignment')
    if (!stale) internalAllOptions.value = response.data.data.map((u) => ({
      value: String(u.id), label: `${u.first_name} ${u.last_name}`.trim(),
      type: u.type, enabled: u.enabled, avatar_url: u.avatar_url
    }))
  } catch (error) {
    if (!stale) emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive', description: handleHTTPError(error).message
    })
  }
})

const selectedInternalAssignees = ref([])
const internalBulkSelection = ref(false)
const internalAllOptions = ref([])
const updateInternalAssignees = (users, { bulk = false } = {}) => {
  selectedInternalAssignees.value = users
  if (bulk) internalBulkSelection.value = true
}
const hasTeam = computed(() => {
  return !!form.values.team_id
})

const hasAgent = computed(() => {
  if (conversationMode.value === 'internal') return selectedInternalAssignees.value.length > 0
  return !!form.values.agent_id
})

const handleEmojiSelect = (emoji) => {
  insertContent.value = undefined
  // Force reactivity so the user can select the same emoji multiple times
  nextTick(() => (insertContent.value = emoji))
}

const {
  uploadingFiles,
  handleFileUpload,
  handleFileDelete,
  uploadFiles,
  mediaFiles,
  clearMediaFiles
} = useFileUpload({
  linkedModel: 'messages'
})

const isDisabled = computed(() => {
  if (loading.value || uploadingFiles.value.length > 0) return true
  if (hasPendingInlineUpload(form?.values?.content)) return true
  return false
})

const formSchema = z.object({
  subject: z.string().min(1, t('validation.subjectCannotBeEmpty')),
  content: z.string().min(1, t('validation.messageCannotBeEmpty')),
  inbox_id: z.any().optional(),
  team_id: z.any().optional(),
  agent_id: z.any().optional(),
  contact_email: z.any().optional(),
  first_name: z.any().optional(),
  last_name: z.string().optional()
})

onUnmounted(() => {
  clearTimeout(timeoutId)
  clearMediaFiles()
  conversationStore.resetMacro(MACRO_CONTEXT.NEW_CONVERSATION)
  macroStore.setCurrentView(previousMacroView)
  emitter.emit(EMITTER_EVENTS.SET_NESTED_COMMAND, {
    command: null,
    open: false
  })
})

onMounted(() => {
  previousMacroView = macroStore.currentView
  macroStore.setCurrentView('starting_conversation')
  emitter.emit(EMITTER_EVENTS.SET_NESTED_COMMAND, {
    command: 'apply-macro-to-new-conversation',
    open: false
  })
  nextTick(() => {
    emailInputRef.value?.$el?.focus()
  })
})

const form = useForm({
  validationSchema: toTypedSchema(formSchema),
  initialValues: {
    inbox_id: null,
    team_id: null,
    agent_id: null,
    subject: '',
    content: '',
    contact_email: '',
    first_name: '',
    last_name: ''
  }
})


watch(emailQuery, (newVal) => {
  form.setFieldValue('contact_email', newVal)
  if (selectedContact.value && newVal !== selectedContact.value.email) {
    selectedContact.value = null
    form.setFieldValue('first_name', '')
    form.setFieldValue('last_name', '')
  }
})

const handleSearchContacts = async () => {
  clearTimeout(timeoutId)
  timeoutId = setTimeout(async () => {
    const query = emailQuery.value.trim()

    if (query.length < 3) {
      searchResults.value.splice(0)
      return
    }

    try {
      const resp = await api.searchContacts({ query })
      searchResults.value = [...resp.data.data]
      highlightedIndex.value = -1
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
      searchResults.value.splice(0)
    }
  }, 300)
}

const highlightedIndex = ref(-1)

const handleSearchKeydown = (e) => {
  if (!searchResults.value.length) return
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    highlightedIndex.value = Math.min(highlightedIndex.value + 1, searchResults.value.length - 1)
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    highlightedIndex.value = Math.max(highlightedIndex.value - 1, 0)
  } else if (e.key === 'Enter' && highlightedIndex.value >= 0) {
    e.preventDefault()
    selectContact(searchResults.value[highlightedIndex.value])
  } else if (e.key === 'Escape') {
    searchResults.value.splice(0)
    highlightedIndex.value = -1
  }
}

const selectContact = (contact) => {
  selectedContact.value = contact
  emailQuery.value = contact.email
  form.setFieldValue('first_name', contact.first_name)
  form.setFieldValue('last_name', contact.last_name || '')
  searchResults.value.splice(0)
  highlightedIndex.value = -1
}


const createConversation = form.handleSubmit(async (values) => {
  loading.value = true

  try {
    const internalAssigneeIDs = selectedInternalAssignees.value.map((agent) => Number(agent.value))
    // Convert ids to numbers if they are not already
    values.inbox_id = Number(values.inbox_id)
    values.team_id = values.team_id ? Number(values.team_id) : null
    values.agent_id = values.agent_id ? Number(values.agent_id) : null

    if (conversationMode.value === 'internal') {
      values.agent_id = internalAssigneeIDs[0] || null
      if (internalAssigneeIDs.length) {
        values.agent_ids = internalAssigneeIDs
        values.bulk_selection = internalBulkSelection.value
      }

      if (!values.agent_id && !values.team_id) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: 'Bitte Mitarbeiter oder Team auswählen'
        })
        return
      }

      // The server resolves the configured inbox and the recipient. Do not send
      // external-mode contact state or installation-specific database IDs.
      delete values.inbox_id
      delete values.contact_email
      delete values.first_name
      delete values.last_name
      delete values.external_user_id

      values.subject = `[INTERN] ${values.subject}`
      values.custom_attributes = {
        private: true,
        internal: true
      }
    }
    
    // Array of attachment ids.
    values.attachments = mediaFiles.value.map((file) => file.id)
    if (conversationMode.value === 'external' && selectedContact.value?.external_user_id) {
      values.external_user_id = selectedContact.value.external_user_id
    }
    // Form data is a snapshot from search; never let it overwrite the stored contact.
    values.reuse_contact = true
    // Initiator of this conversation is always agent
    values.initiator = UserTypeAgent
    console.log('CREATE PAYLOAD', values)
    const conversation = await api.createConversation(values)
    const conversationUUID = conversation.data.data.uuid


    // Get macro from context, and set if any actions are available.
    const macro = conversationStore.getMacro(MACRO_CONTEXT.NEW_CONVERSATION)
    if (conversationUUID !== '' && macro?.id) {
      try {
        await api.applyMacro(conversationUUID, macro.id, macro.actions)
      } catch (error) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: handleHTTPError(error).message
        })
      }
    }
    dialogOpen.value = false
    form.resetForm()
    selectedInternalAssignees.value = []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    loading.value = false
  }
})

/**
 * Watches for changes in the macro id and update message content.
 */
watch(
  () => conversationStore.getMacro(MACRO_CONTEXT.NEW_CONVERSATION).id,
  () => {
    const content = conversationStore.getMacro(MACRO_CONTEXT.NEW_CONVERSATION).message_content
    if (content) form.setFieldValue('content', content)
  },
  { deep: true }
)
</script>
