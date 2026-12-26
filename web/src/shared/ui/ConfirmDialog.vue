<script setup lang="ts">
// ConfirmDialog asks to confirm a destructive action, and tells its failure. The parent
// holds its state: it may outlive the button that opened it, which the action removes.
defineProps<{
  titleId: string
  title: string
  text: string
  // Why the action failed, if it did.
  error?: string
  loading: boolean
  cancel: string
  confirm: string
}>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ confirm: [] }>()
</script>

<template>
  <v-dialog v-model="open" max-width="28rem" :aria-labelledby="titleId">
    <v-card>
      <v-card-title :id="titleId" tag="h2" class="text-title-large text-wrap">
        {{ title }}
      </v-card-title>
      <v-card-text>
        <p class="text-body-medium">{{ text }}</p>
        <v-alert v-if="error" type="error" variant="tonal" class="mt-4">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">{{ cancel }}</v-btn>
        <v-btn
          color="error"
          variant="flat"
          :loading="loading"
          class="confirm-delete"
          @click="emit('confirm')"
        >
          {{ confirm }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
