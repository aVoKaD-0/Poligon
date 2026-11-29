#!/bin/sh
set -eu
protoc -I contracts/upstream/environment/contracts/proto \
  --go_out=. --go_opt=module=github.com/poligon/platform \
  --go_opt=Mpoligon/environment/v1/environment.proto=github.com/poligon/platform/gen/environmentv1 \
  --go_opt=Mpoligon/control/v1/control.proto=github.com/poligon/platform/gen/controlv1 \
  --go-grpc_out=. --go-grpc_opt=module=github.com/poligon/platform \
  --go-grpc_opt=Mpoligon/environment/v1/environment.proto=github.com/poligon/platform/gen/environmentv1 \
  --go-grpc_opt=Mpoligon/control/v1/control.proto=github.com/poligon/platform/gen/controlv1 \
  contracts/upstream/environment/contracts/proto/poligon/environment/v1/environment.proto
