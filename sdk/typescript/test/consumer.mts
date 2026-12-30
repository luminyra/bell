import { BellClient, type HttpOptions, type Bell } from '@luminyra/bell'

declare const options: HttpOptions
const inbox: Promise<Bell.ListInboxResponse> = new BellClient(options).listInbox({ pageSize: 10 })
// @ts-expect-error Outside the typed user API.
new BellClient(options).send({})

import { BellInbox, registerDevice } from '@luminyra/bell'
const watch = new BellInbox(new BellClient(options), { onChange: s => console.log(s.unreadCount), onError: console.error })
watch.close()
// @ts-expect-error APNs registration requires the environment.
registerDevice({ setPushToken: async () => ({}) }, { provider: 'apns', token: 'abc' })
