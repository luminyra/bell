# bell/event

What [bell](https://github.com/luminyra/bell) tells other services of: the types, NATS subjects and JSON bodies of the events it publishes to NATS JetStream and posts to apps' webhooks, and the body of the webhooks of its webhook channel.

```sh
go get github.com/luminyra/bell/event@latest
```

The module depends on the standard library and dove's event envelope alone, so any service can decode bell's events without bell's gRPC contract. `TypeOf` tells what an event is, `Decode[event.InboxItemData]` reads it, and their errors on a body that is not an event match `ErrMalformed`. The [SDK](../sdk) receives the events by webhook or with dove.

It was `github.com/luminyra/bell/api/event` before; change the import path, the names are the same.
