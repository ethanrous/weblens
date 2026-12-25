import { WsAction, type WsSubscriptionType } from '~/types/websocket'

const subs = new Map<string, { subscriptionType: WsSubscriptionType; shareID?: string }>()

export function useReconnectListener() {
    function addSub(subscribeKey: string, subscriptionType: WsSubscriptionType, shareID?: string) {
        subs.set(subscribeKey, { subscriptionType, shareID })
    }

    function removeSub(subscribeKey: string) {
        subs.delete(subscribeKey)
    }

    // Takes the websocket send function as a parameter (rather than importing
    // the store or FileBrowserApi) to avoid a module import cycle.
    function replay(send: (data: object) => void) {
        for (const [subscribeKey, { subscriptionType, shareID }] of subs) {
            send({ action: WsAction.Subscribe, subscriptionType, subscribeKey, content: { shareID } })
        }
    }

    return { addSub, removeSub, replay }
}
