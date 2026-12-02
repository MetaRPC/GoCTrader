# GoCTrader

Go SDK for the MetaRPC CTrader API. It reads accounts, streams prices and trades over gRPC, so you run no trading terminal.

!!! warning "Demo accounts only for now"
    The production service currently accepts CTrader demo accounts, not live ones.

!!! danger "Money: disconnect"
    An open connection is billed until you call `Disconnect`. The first hour is the minimum. Closing your program does not stop it.
    Ctrl+C ends a Go program at once and skips every `defer`: see [Getting started](getting_started.md#ctrlc).

The endpoint is `ct.mrpc.pro:443` (gRPC over TLS).

| Page | What you find there |
| :-- | :-- |
| [Getting started](getting_started.md) | install, sign in, first read |
| [CTraderAccount](account.md) | one method per API call |
| [CTraderService](service.md) | plain values and symbol names |
| [CTraderSugar](sugar.md) | one-line trading |
| [Trading safely](trading_safety.md) | what to do when an answer is lost |
| [Streaming](streaming.md) | live prices, positions and account figures |
| [Errors](errors.md) | `APIError` and its codes |
