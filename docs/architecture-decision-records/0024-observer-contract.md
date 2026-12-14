# ADR-0024: Read-only observer contract with attribution and change detection

Status: Selected for EPIC-011 TASK-046; implemented by TASK-047–051. TASK-047 implements attribution, TASK-048 the opt-in projections and active filters, TASK-049 the change marker, TASK-050 the observer profile, peer check, client-header audit and sensitivity classification, and TASK-051 the reference caller's project ref, the skill guidance and the machine-readable help rows, with its package qualification recorded in [TESTING](../../TESTING.md#observer-qualification-task-051). TASK-052 prepared the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md). The complete selected contract is the [observer contract](../contracts/observer.md).

## Context

Gul plans to show, on a phone or desktop, which project occupies a shared VM or the `mulgae-review` lock and who is waiting. Haepari records no project attribution on admissions or lock requests. Its Unix-socket API is documented only as the CLI's private wire, and a dashboard has no change signal that respects the rule against status polling (HP-REQ-014). The controller does not yet check the peer credential that the [architecture](../architecture.md#process-and-installation-model) requires where supported.

The shared vocabulary is "Aquarium interface set v1", Rev 1.5.1 (Gul commit `1e4a710`, read at `062c52b`). Master approved the direction on 2026-11-29 (Q1–Q6 and D7–D16 in the [decision record](#decision-record)). D52 answers which installation Gul binds (Q7). The frozen F1 Job, result and envelope schemas and the F3 consumer surface must not change, and older clients and controllers must keep working in both directions.

## Decision

- **Attribution.** An optional, capability-gated `context_refs` body field on `POST /v1/jobs` and `POST /v1/locks/acquire` is the only stored carrier. Refs stay outside every identity digest, receipt and request key, and the first recorded value wins on replay. The short-lived CLI adds explicit `--context-ref` values and, as the one recorded exception to product independence, reads `AQUARIUM_CONTEXT` with the shared merge and bounds. The controller, runner and workloads never see the variable. The `Aquarium-Context` header is audit-only.
- **Reads.** Job listing and inspection return `suite` and `context_refs`, and lock rows return `context_refs`, only with the `attribution=1` opt-in, because existing consumers decode those shapes as closed objects. `active=1` selects current rows in bounded pages.
- **Change marker.** `GET /v1/changes/wait` returns an enveloped `{epoch, generation}` pair. The generation is the in-memory counter of counted ledger commits ([amended](#amendment-2026-12-11-d-co-12)), and the epoch changes per controller process. A timeout returns the unchanged pair. The marker carries no data, history, progress or authority.
- **Observer profile.** Static Describe and operation-manifest documents name seven remote reads and classify every other route `local_only`. A six-code error table follows D52 for observer-read storage failures. A single-file contract and the manifest are pinned by digest. On darwin, the socket refuses a peer whose UID differs from the controller's, keeping file modes mandatory. Valid client-context headers are recorded in a bounded private audit file that never advances the marker.
- **Sensitivity.** Haepari redacts nothing. It publishes a per-operation field classification and a per-kind event payload allowlist that an observer applies on its server side; unlisted fields and kinds are denied.
- **Capabilities.** `attribution/v1`, `observer-reads/v1`, `controller-observation/v1` and `observer-profile/v1`, each advertised by its implementing Task. The CLI gates each new flag and command on its capability and reports a missing one as a stderr `UNSUPPORTED` issue with exit 2, sending no operation request.
- **Storage.** Private schema 14 (`context-refs-v14`) adds one refs table and two partial indexes for the active filters. It never backfills or rewrites historical bytes.
- **Compatibility.** The F1 record lists the additive delta and one conformance tightening, the peer refusal of different-UID callers such as root through `sudo`. F2 and F3 are untouched: the reference wrapper passes its project ref through `AQUARIUM_CONTEXT`, which every CLI version accepts or ignores.

## Alternatives and consequences

- **Header as the stored carrier.** §4.2 and §7.4 name `Aquarium-Context` as the I1 carrier. A header bypasses the closed frozen bodies and the capability gate, so an older controller would silently drop it, and D9 makes client headers advisory. The body field gives explicit version behavior; the header stays audit-only. The [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#11-request-to-gul-init-05-e27) states the difference to Gul (G-18).
- **Bare change marker.** A bare `{epoch, generation}` body would need no Gul mapping change but would cost the native `/v1` envelope its first exception. The enveloped marker keeps every `/v1` response in one shape, and Gul unwraps `data`.
- **Per-operation error scoping.** A per-operation error table would need extension keys that the closed manifest does not allow. The manifest-wide table is harmless for local-only operations, because they are never routed.
- **A new read-failure code.** A dedicated observer code would change the frozen error vocabulary. The D52 route classes observer-read `STORAGE_UNAVAILABLE` as `unavailable` instead, with the native wire unchanged.
- **Single-state lock filter.** The registration-time plan proposed paging queued and granted lock requests separately. No consumer needs it, so one `active` meaning covers both lists, and each row's `state` separates holder from waiter.

Consequences:

- Gul must apply the recorded differences, listed in the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#10-interface-set-rev-151-reconciliation) as Gul:E27-T1 items. Consumers gate opt-ins on advertised capabilities and never infer support from a rejection.
- Schema 14 is a one-way upgrade, and an older system controller appears `unavailable` to Gul until a separately authorized upgrade.
- The marker may advance spuriously, and corruption that surfaces as `INVALID_REQUEST` is misclassified; both are published limitations.
- Root callers through `sudo` lose socket access on macOS; the v0.1.2 release notes state it.
- The event allowlist must change with every new event kind, and coverage tests enforce this.

## Decision record

Master approved the direction on 2026-11-29, after Haepari reviewed the shared interface specification against its own source and documents. The approval covered plan registration only and granted no execution authority. An independent review of the registered plans followed on the same day, and Master applied it to the registration (D31). D-numbers refer to Appendix A of the shared interface set, and "§" means one of its sections. The [observer contract](../contracts/observer.md) holds the selected behavior and wins where it is more specific.

| Topic | Decision | Source |
| --- | --- | --- |
| Read surface | The Unix-socket API becomes a supported observer contract for a named read subset. Gul maps the native `haepari.envelope/v1`; the envelope does not change. | Q1 (a), D7 |
| Attribution and identity | `context_refs` travel beside the canonical request. They enter neither the Job deduplication digest nor the lock payload digest. On replay the first recorded value wins and no conflict is raised. | Q2 (a), D11 |
| Ambient context | The short-lived `haepari` CLI reads `AQUARIUM_CONTEXT`. The controller, the runner and every other long-lived process never read it and never pass an inherited value to a workload. This is a bounded, recorded exception to product independence. | Q3 (a), D13 |
| Merge and bounds | Explicit refs come first, then ambient refs, de-duplicated with the first occurrence kept. A malformed explicit ref, or more than 16 explicit refs, is rejected before any effect. An unparseable variable, or one whose `v` is not 1, is ignored as a whole. Each invalid ambient ref, and each ambient ref beyond the sixteenth slot, is dropped individually. Every ambient case proceeds with exactly one diagnostic. Limits: 16 refs per record, 256 bytes per ref, 4,096 bytes for the serialized variable. | D10, D25 |
| Project ref | `aq:git:repo:<sha256>` over the canonical absolute path of the Git common directory, with an optional `aq:git:worktree:<sha256>`. Callers compute it exactly as the specification defines, and Haepari returns it with the record. The controller computes no ref, stores refs opaquely and never accepts a raw path as a ref. | Q4 (a), D12 |
| Change detection | A controller-wide blocking change marker. The HP-REQ-014 rule against status polling stays. | Q5 (a) |
| Remote scope | Read-only. Every mutation is `local_only` in the first operation manifest. | Q6 (a), D16 |
| Errors | A static per-code table: code, HTTP status or exit, action class and retryability. Gul never forwards `message` text remotely. | D8 |
| Client headers | The shared client-context headers are advisory. The controller records them for audit under a bounded rule that the first Task defines. They neither grant nor restrict authority, and absent headers mean a local caller. | D9 |
| Instance binding | One registered instance: an explicit absolute root and a pinned `installation_id`, with no discovery. | D14 |
| Installation binding (Q7) | Answered on 2026-12-09 by D52, which amends D14, D18 and D45 (§9, §12 item 1). In production, Gul.app registers the system Haepari installation read-only, by its state root and pinned `installation_id`, with no hardcoded path. All development, testing, qualification and acceptance, including every E26 and E27 run, use isolated temporary installations and never connect to the system installation. Upgrading or restarting the system controller is outside EPIC-011 and Gul (D33) and needs separate authorization. Residual limit: an older system controller appears `unavailable` to Gul until such an upgrade. No Task selects, inspects or changes an installed controller, LaunchAgent or state root on this question's account. The [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#5-installation-binding-and-q7) restates the answer. | Q7, D52 |
| Timing | Register now, in the open v0.1.2 cycle. | Q8 |
| Qualification | The exact-candidate real-VM loop stays inside this Epic's qualification Task. | D22 |

### Outside this decision

- Remote-eligible mutations. Candidates at most are Job cancel, resource pause and cancelling a queued lock request; each needs a later decision and a separate Epic. Submit and run, manual completion, recovery, purge, export, resource registration and update, service and relocation commands, and lock acquire, renew and release stay local.
- The deferred external-lease design and its `caller_ref` field stay deferred; this Epic does not revive them.
- Migrating existing output to another envelope.
- Publication, host installation, controller replacement and sending any consumer request. Each keeps its separate authority.

## Amendment (2026-12-11, D-CO-12)

TASK-049 counts commits, not broadcasts. A VM power observation that repeats the previous observation's power, configuration revision and VM UUID still commits and broadcasts, so internal subscribers wake as before. It does not advance the generation, because it changes only the observation revision and evidence digest, which no read-subset projection reads. Without this rule, every scheduler pass over a VM Job refused for host capacity would advance the marker about once per second with no visible change. The first observation and any change of power, configuration revision or VM UUID are counted, and the contract lists them as spurious advances. An inventory test pins the single uncounted call site and the files that read VM observations, so a new reader in the read subset reopens this decision.
