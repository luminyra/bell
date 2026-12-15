# bell/api

The API of [bell](https://github.com/luminyra/bell): the protobuf definitions in [proto/bell/v1](proto/bell/v1), their Go, gRPC and trans bindings in `gen/go/bell/v1`, and the event types in [event](event), which need only the standard library.

```sh
go get github.com/luminyra/bell/api
```

```go
import (
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/api/event"
)
```

Go backends usually want the [sdk](../sdk) instead, which uses these types.

## License

[MIT](../LICENSE)
