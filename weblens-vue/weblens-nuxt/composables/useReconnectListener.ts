import { WsAction, type WsSubscriptionType } from '~/types/websocket'

const subs = new Map<string, object>()

export function useReconnectListener() {
    // Returns the message that starts the subscription. replay sends it again.
    function addSub(subscribeKey: string, subscriptionType: WsSubscriptionType, shareID?: string) {
        const message = { action: WsAction.Subscribe, subscriptionType, subscribeKey, content: { shareID } }
        subs.set(subscribeKey, message)

        return message
    }

    function removeSub(subscribeKey: string) {
        subs.delete(subscribeKey)
    }

    // Takes the websocket send function as a parameter (rather than importing
    // the store or FileBrowserApi) to avoid a module import cycle.
    function replay(send: (data: object) => void) {
        subs.forEach((message) => send(message))
    }

    return { addSub, removeSub, replay }
}
