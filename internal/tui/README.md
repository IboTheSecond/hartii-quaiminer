# Hartii Camel terminal observer

The Go package consumes public telemetry. The preview uses local fixtures and
labels its output **SIMULATION**. It needs no miner process, RPC or wallet.

```sh
go run ./cmd/tui-preview --fixture cycle
go run ./cmd/tui-preview --json --fixture halt
go run ./cmd/tui-preview --frame --fixture ready --width 92 --tui-charset unicode
go run ./cmd/tui-preview --frame --fixture credited --width 64 --tui-charset ascii
```

In the Windows and Linux consoles, the interactive preview polls the console
size, redraws changed rows, and restores the cursor and screen on completion
or Ctrl+C. Other platforms and redirected output use plain text automatically.
Use `--frame` for a printable frame, `--json` for NDJSON, and `--tui` to
require an ANSI terminal. `NO_COLOR` and `CLICOLOR=0` disable styling while
retaining interactive cursor controls. `--tui-speed off` stops motion while
keeping telemetry current.

## Miner integration

1. Keep verification and status commands on their existing writers. Resolve
   the output mode only when starting the optional mining observer.
2. Provide a `tui.Sink` via the mining command's adapter. Use `tui.NopSink{}`
   when no observer is selected. Publish value-only snapshots from existing
   engine state and send explicit `Halt` or `DeskFail` events when known.
   Supply public summaries rather than raw upstream errors. If timestamping
   events, use one local clock domain.
3. Give `tui.Run` its own goroutine and cancellation context. Leave terminal
   I/O outside the engine loop. Start the observer before producers and close
   the bus after they finish if shutdown must drain all admitted events.
   An arbitrary blocked writer cannot be interrupted by context. Where the
   output transport supports deadlines, give it a bounded write deadline.
4. Count `Published` only after successful local publication. Use
   `Included` for verified inclusion, `Credited` for a verified lock credit,
   `SalePending` for seller proceeds available to withdraw, and `Paid` only
   for a confirmed destination receipt. Feed verified events from the miner
   adapter. The view makes no network queries.

The bus reserves its queue for transient activity. Snapshots and fail-closed
state use a separate atomic slot. Failed states persist until a healthy
snapshot clears the latch. A slow reader can miss intermediate snapshots or
activity, so the stream is unsuitable as an audit log. The default queue is
64 events and exposes a cumulative drop count in the headless output.

## Improvements made

- Added a printable frame mode to inspect width and state without a TTY.
- Reworked the handoff's publication and credit sprite text to preserve the
  difference between local publication, credit, and payment.

## Ideas deferred

- Wire the adapter into the actual miner once its source is available.
- Add interactive hotkeys and native console support beyond Windows and Linux
  if they can preserve the standalone observer's shutdown and I/O contract.
