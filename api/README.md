# bell/api

The API of [bell](https://github.com/luminyra/bell): the protobuf definitions in [proto/bell/v1](proto/bell/v1) and their Go, gRPC and trans bindings in `gen/go/bell/v1`. The events bell sends are in the module [bell/event](../event).

```sh
go get github.com/luminyra/bell/api
```

```go
import bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
```

Go backends usually want the [sdk](../sdk) instead, which uses these types.

## License

[MIT](../LICENSE)
