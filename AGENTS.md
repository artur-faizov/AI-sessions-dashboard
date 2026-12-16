# Agent instructions

Before every commit, run and get all green (under a minute; CI runs the same):

```sh
go vet ./...
go test ./...
node --test test/*.test.mjs
```
