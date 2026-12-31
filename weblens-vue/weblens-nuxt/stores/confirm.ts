import { defineStore } from 'pinia'

const useConfirmDialog = defineStore('confirm', () => {
    const isOpen = ref(false)
    const verb = ref('')
    const itemName = ref('')
    const note = ref('')
    const callback = ref<(() => void | Promise<void>) | null>(null)

    function open({
        actionVerb = '',
        actionItemName = '',
        actionNote = '',
        onAccept = null,
    }: {
        actionVerb?: string
        actionItemName?: string
        actionNote?: string
        onAccept?: (() => void | Promise<void>) | null
    } = {}) {
        isOpen.value = true

        verb.value = actionVerb
        itemName.value = actionItemName
        note.value = actionNote
        callback.value = onAccept
    }

    function close() {
        isOpen.value = false
        verb.value = ''
        itemName.value = ''
        note.value = ''
        callback.value = null
    }

    async function accept() {
        await callback.value?.()

        close()
    }

    return {
        isOpen,
        verb,
        itemName,
        note,
        callback,

        open,
        accept,
        cancel: close,
    }
})

export default useConfirmDialog
