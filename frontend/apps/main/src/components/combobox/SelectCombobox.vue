<template>
  <ComboBox
    :model-value="normalizedValue"
    @update:model-value="$emit('update:modelValue', $event)"
    @select="$emit('select', $event)"
    :items="sortedItems"
    :placeholder="placeholder"
    :align="align"
    :keep-open="keepOpen"
  >
    <!-- Custom trigger passthrough -->
    <template v-if="$slots.trigger" #trigger="slotProps">
      <slot name="trigger" v-bind="slotProps" />
    </template>

    <template v-if="$slots.footer" #footer="slotProps">
      <slot name="footer" v-bind="slotProps" />
    </template>

    <template v-if="allowAll" #before-items>
      <CommandItem value="action:select-all" @select="$emit('select-all')">
        <UsersRound class="mr-2 h-7 w-7" />
        <span>{{ t('conversation.employees.all') }}</span>
        <Check class="ml-auto h-4 w-4" :class="allSelected ? 'opacity-100' : 'opacity-0'" />
      </CommandItem>
    </template>

    <!-- Items -->
    <template #item="{ item }">
      <div class="flex items-center gap-2">
        <!--USER -->
        <div v-if="type === 'user'" class="relative">
          <Avatar class="w-7 h-7">
            <AvatarImage :src="item.avatar_url || ''" :alt="item.label.slice(0, 2)" />
            <AvatarFallback>{{ item.label.slice(0, 2).toUpperCase() }}</AvatarFallback>
          </Avatar>
          <StatusDot
            v-if="item.availability_status"
            :status="item.availability_status"
            size="sm"
            class="absolute bottom-0 right-0 border border-background"
          />
        </div>

        <!-- Others -->
        <span v-else-if="item.emoji">{{ item.emoji }}</span>
          <div class="flex items-center justify-between w-full">

            <div class="flex items-center gap-2">
              <span>{{ item.displayLabel ?? item.label }}</span>

              <span
                v-if="isCurrentUser(item)"
                class="text-muted-foreground text-xs"
              >
                ({{ t('globals.terms.you') }})
              </span>
            </div>

            <div class="flex items-center gap-2">

              <button
                v-if="type === 'user' && item.value !== 'none'"
                class="text-yellow-500 text-sm"
                @click.stop="toggleFavorite(item.value)"
              >
                {{
                  favoriteAgents.includes(String(item.value))
                    ? '★'
                    : '☆'
                }}
              </button>

              <slot
                name="item-right"
                :item="item"
              />

            </div>

          </div>
        <span v-if="isCurrentUser(item)" class="text-muted-foreground text-xs"
          >({{ t('globals.terms.you') }})</span>

      </div>
    </template>

    <!-- Selected -->
    <template #selected="{ selected }">
      <div class="flex items-center gap-2 min-w-0">
        <div v-if="selected" class="flex items-center gap-2 min-w-0">
          <!--USER -->
          <div v-if="type === 'user'" class="relative shrink-0">
            <Avatar class="w-7 h-7">
              <AvatarImage :src="selected.avatar_url || ''" :alt="selected.label.slice(0, 2)" />
              <AvatarFallback>{{ selected.label.slice(0, 2).toUpperCase() }}</AvatarFallback>
            </Avatar>
            <StatusDot
              v-if="selected.availability_status"
              :status="selected.availability_status"
              size="sm"
              class="absolute bottom-0 right-0 border border-background"
            />
          </div>

          <!-- Others -->
          <span v-else-if="selected.emoji" class="shrink-0">{{ selected.emoji }}</span>
          <span class="truncate">{{ selected.displayLabel ?? selected.label }}</span>
          <span
            v-if="isCurrentUser(selected)"
            class="text-muted-foreground text-xs shrink-0"
            >({{ t('globals.terms.you') }})</span
          >
        </div>
        <span v-else class="truncate">{{ placeholder }}</span>
      </div>
    </template>
  </ComboBox>
</template>

<script setup>
import { computed } from 'vue'
import { UsersRound, Check } from 'lucide-vue-next'
import { CommandItem } from '@shared-ui/components/ui/command'
import { storeToRefs } from 'pinia'
import { useEmployeeFavoritesStore } from '@/stores/employeeFavorites'
import { Avatar, AvatarImage, AvatarFallback } from '@shared-ui/components/ui/avatar'
import ComboBox from '@shared-ui/components/ui/combobox/ComboBox.vue'
import StatusDot from '@shared-ui/components/StatusDot.vue'
import { useUserStore } from '@/stores/user'
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
const userStore = useUserStore()
const favoritesStore = useEmployeeFavoritesStore()
const { favoriteAgents } = storeToRefs(favoritesStore)
const { toggleFavorite } = favoritesStore

const props = defineProps({
  allowAll: Boolean,
  allSelected: Boolean,
  modelValue: [String, Number, Object],
  placeholder: String,
  items: Array,
  type: {
    type: String
  },
  align: {
    type: String,
    default: 'center'
  },
  keepOpen: {
  type: Boolean,
  default: false
}
})

const normalizedValue = computed(() => String(props.modelValue || ''))
const sortedItems = computed(() => {

  if (props.type !== 'user') {
    return props.items
  }

  return [...props.items].sort((a, b) => {

    // "none" immer unten
    if (a.value === 'none') return 1
    if (b.value === 'none') return -1

    const aFav =
      favoriteAgents.value.includes(String(a.value))

    const bFav =
      favoriteAgents.value.includes(String(b.value))

    if (aFav && !bFav) return -1
    if (!aFav && bFav) return 1

    return a.label.localeCompare(b.label)
  })
})

const isCurrentUser = (item) => {
  return (
    props.type === 'user' &&
    item.value !== 'none' &&
    String(item.value) === String(userStore.userID)
  )
}

defineEmits(['update:modelValue', 'select', 'select-all'])

</script>
