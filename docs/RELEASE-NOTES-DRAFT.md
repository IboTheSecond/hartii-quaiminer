# hartii-quaiminer v1.1.1

**The documented start command did not work since 1.0.0.** `hartii-quaiminer lock3 -sha 127.0.0.1:3333` stopped at once with "automatic anchor requires a private checkpoint directory", on Windows, Linux and macOS. If you tried the miner and it stopped there, download this version and run the same command.

- The miner now makes its own private safety folder and prints its path at start.
- A start that fails before any work (port in use, no peers, no new block) does not block your next one.
- One miner per folder: serve all your hardware from one command, or give the second one its own folder and port.
- The safety rule is unchanged: after a crash while mining, the miner asks you to check a block before it starts again, and prints how.

Tested on Windows against the live network with no mining hardware connected. Linux and macOS are covered by the automated tests in the release build.

- **Known:** pressing Ctrl+C at the very moment a new block is being checked can still count as an unclean stop. The miner then prints how to start again.
