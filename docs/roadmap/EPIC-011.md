# EPIC-011: Cockpit observer contract

Prepare Haepari v0.1.2 to tell a same-user observer which project occupies a shared resource or advisory lock and who is waiting, without status polling and without giving that observer any mutation.

Identity, lifecycle status, order and actual prerequisites belong to the [canonical roadmap](../roadmap.md). Detailed SOT: [Cockpit observer contract](../TODO-COCKPIT-OBSERVER-CONTRACT.md). Canonical Outcomes: [observer contract](../contracts/observer.md), [ADR-0024](../architecture-decision-records/0024-observer-contract.md), and [verification criteria](../verification.md). All checkboxes below are future acceptance criteria; this registration executes none of them. TASK-046 defines the selected [observer contract](../contracts/observer.md), HP-REQ-088–093 and V73–V80 without changing historical traceability or accepted evidence.

## TASK-046

### Define the observer contract and attribution decisions

Requirement coverage: HP-REQ-088, HP-REQ-089, HP-REQ-090, HP-REQ-091, HP-REQ-092, HP-REQ-093.

Why: admissions and lock requests carry no project attribution, the Unix-socket API is documented only as the CLI's private wire, and a dashboard has no change signal that respects the rule against status polling.

#### Implement

- [x] Recheck the planning observations against the current tree and record the selected observer contract, attribution rules, ambient-context exception and unsupported states in an ADR and the affected canonical contracts.
- [x] Define the attribution fields, merge order and bounds, first-writer-wins replay, capability names, the change marker, the named read subset, operation classes, the per-code error table and the field sensitivity classification, including the display allowlist for each event kind.
- [x] Settle every item the Detailed SOT lists under its review items for first Tasks, and assign each one's acceptance to its named Task.
- [x] Record each additive delta to the frozen F1 surface, and reconcile requirement and verification mappings before implementation; preserve historical contract bytes and accepted evidence.

#### Do not

- [x] Do not call a planned interface implemented, change a frozen Job, result or envelope schema, or mark any mutation remote-eligible.

#### Verify

- [x] Resolve the contract against the current admission, lock, observer, trust-boundary and installation authorities, the shared interface text cited by the Detailed SOT and its acceptance matrix.

#### Done when

- [x] The contract, compatibility treatment, limitations and Task-owned acceptance evidence are decision complete and reviewed.

## TASK-047

### Implement attribution on admissions and lock requests

Requirement coverage: HP-REQ-088.

#### Implement

- [x] Accept optional context references beside the canonical Job submission and lock acquisition, store them outside both identity digests, and keep the first recorded value on replay.
- [x] Add the explicit CLI option and the ambient read in the short-lived CLI only, with the selected merge order, bounds, refusals and diagnostics.
- [x] Gate the new request field on the advertised capability, and migrate the private store without inventing references for existing records.

#### Do not

- [x] Do not change a deduplication or payload digest, read ambient context in the controller or runner, pass an inherited value to a workload, or take a scheduling or authorization decision from a reference.

#### Verify

- [x] Verify replay with different, missing and reordered references, unchanged digests and saved-key recovery, both client/controller version directions, malformed and overflowing input, and migration from the prior schema.

#### Done when

- [x] Attribution is recorded under the complete contract, and requests without references behave exactly as before.

## TASK-048

### Expose attribution and active filters in read projections

Requirement coverage: HP-REQ-089.

#### Implement

- [x] Return recorded references in Job listing and inspection and on lock request rows, and the submitted suite in Job listing and inspection, omitting absent values.
- [x] Add the selected active-state filters to lock and Job listing, with cursors bound to them.

#### Do not

- [x] Do not return the submitted spec, alter the frozen receipt or admission identity, or present an absent reference as a known empty value.

#### Verify

- [x] Verify bounded pages of current entries over a long ended history, stable continuation while state changes, and unchanged output for existing callers.

#### Done when

- [x] An observer reads current occupancy, waiters and their attribution in bounded pages without walking history.

## TASK-049

### Implement the controller-wide change marker

Requirement coverage: HP-REQ-090.

#### Implement

- [x] Deliver the blocking change-marker read over the Unix socket and the CLI, built on the existing commit generation, with a restart epoch and a bounded caller timeout.
- [x] Advertise the selected capability and document the marker as a wake-up signal only.

#### Do not

- [x] Do not add a polling contract, a durable change history, a data-carrying stream or a new scheduler signal, and do not treat the marker as progress or authority.

#### Verify

- [x] Verify that no committed change is lost between a read and a wait, that a restart appears as a new epoch, that clock-only progress wakes nobody, and that timeouts and nested-caller rules hold.

#### Done when

- [x] An observer detects controller-wide change without status polling and the existing wait and follow behavior is unchanged.

## TASK-050

### Publish the observer profile and enforce peer ownership

Requirement coverage: HP-REQ-091.

#### Implement

- [ ] Enforce the peer-ownership check on the control socket where the platform supports it, keeping filesystem permissions mandatory.
- [ ] Publish the static describe document and operation manifest for the named read subset, including classes, blocking and effect markers, event modes and the per-code error table, with every mutation local-only.
- [ ] Publish the field sensitivity classification in the canonical contract, with the display allowlist for each event kind.

#### Do not

- [ ] Do not add a TCP listener, replace the native envelope, infer an operation class from its HTTP method, or grant or restrict authority from advisory client headers.

#### Verify

- [ ] Verify foreign-peer refusal on a supported platform, that the manifest equals the served read subset and the implemented error mapping, that the event allowlist covers every emitted event kind and names no field carrying a handle, and that existing same-user clients keep working.

#### Done when

- [ ] A same-user observer can bind one installation and consume the declared read subset from published documents alone.

## TASK-051

### Qualify observer compatibility, migration and the release candidate

Requirement coverage: HP-REQ-092.

#### Implement

- [ ] Integrate the selected attribution, projection, change-marker and peer-ownership fixtures into the existing test layers, and exercise the packaged binary outside its checkout.
- [ ] Update the reference caller, the paired skill and the affected operator and developer documentation before candidate review, and append the recorded machine-help entries.

#### Verify

- [ ] Run the focused and required common gates, storage compatibility from the prior schema, and both client/controller version combinations.
- [ ] Qualify the exact package's small already-running single-VM release loop under its own execution envelope. Do not repeat the historical full campaign or introduce VM power experiments.

#### Done when

- [ ] Package, compatibility, migration and required local/VM observations are bound to the exact candidate, with remaining limits explicit.

## TASK-052

### Deliver the observer consumer handoff

Requirement coverage: HP-REQ-093.

#### Implement

- [ ] Prepare the producer packet for the observer contract: immutable identities, capabilities, the published profile documents, protocol examples, known limits and the installation-binding rule.
- [ ] Prepare the consumer requests for Mulgae, project wrappers and Gul, and identify every consumer change as consumer-owned work.
- [ ] Separate candidate evidence from the official artifact checks still due after publication, and record the answer to the open installation question if Master has given it.

#### Do not

- [ ] Do not change another repository, select or operate an installed controller for a consumer, send a message without instruction, or claim consumer acceptance or publication from producer evidence.

#### Done when

- [ ] Consumers can adopt attribution and observation from the handoff alone before Haepari v0.1.2 publication. Actual consumer adoption is not a Task or Epic completion criterion.

## Epic acceptance

- [ ] All seven Tasks meet their criteria with original, applicable evidence and affected documentation complete.
- [ ] Attribution is optional, outside every identity digest and first-writer-wins, and requests without it behave as before.
- [ ] An observer reads current occupancy and waiters in bounded pages and detects change without status polling.
- [ ] The read subset is a published, peer-checked, read-only contract, and no mutation is remote-eligible.
- [ ] Final Epic validation and Master's overall acceptance are recorded through the canonical roadmap. Commit, release and installation remain separate effects.
