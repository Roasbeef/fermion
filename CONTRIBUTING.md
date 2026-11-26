# Contributing to Fermion

Write Go so a reviewer can trace one wallet request through validation, transition, effect and completion. Keep representations private at trust boundaries. Give verified objects their capabilities only after checking the evidence. Make zero values conservative. Use distinct types for protocol quantities when interchanging them would change the result.

Keep network IO, clocks and storage at the edges. Apply typed events to privately owned state and return effects for the shell. Bind outstanding work to its request and accepted chain. Handle duplicate delivery, cancellation, reorganization and fallback explicitly. The wallet owns its scan cursor. A negative result applies to a particular watch set and chain.

State wire byte order, bounds, ownership and failure behavior beside the encoders. Check sizes before allocating. Keep the pure Go scalar path as the oracle for SIMD. Write out intermediate steps when they explain a protocol rule. Follow [lnd's code contribution guidelines](https://github.com/lightningnetwork/lnd/blob/master/docs/code_contribution_guidelines.md).

Keep independent protocol vectors, property tests, mutation fuzzing and reproducible simulation seeds with the behavior they exercise. Update the draft BIP, vectors and affected models when a protocol rule changes. Describe which code was run, which model was checked and under what bounds. [Formal suite](formal/README.md) · [Peer harness](integration/README.md)
