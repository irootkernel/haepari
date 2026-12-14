# ADR-0024: Read-only observer contract with attribution and change detection

Status: Selected for EPIC-011 TASK-046; implemented by TASK-047–051. TASK-047 implements attribution, TASK-048 the opt-in projections and active filters, TASK-049 the change marker, TASK-050 the observer profile, peer check, client-header audit and sensitivity classification, and TASK-051 the reference caller's project ref, the skill guidance and the machine-readable help rows, with its package qualification recorded in [TESTING](../../TESTING.md#observer-qualification-task-051). TASK-052 prepares the consumer handoff. The complete selected contract is the [observer contract](../contracts/observer.md).

## Context

Gul plans to show, on a phone or desktop, which project occupies a shared VM or the `mulgae-review` lock and who is waiting. Haepari records no project attribution on admissions or lock requests. Its Unix-socket API is documented only as the CLI's private wire, and a dashboard has no change signal that respects the rule against status polling (HP-REQ-014). The controller does not yet check the peer credential that the [architecture](../architecture.md#process-and-installation-model) requires where supported.

The shared vocabulary is "Aquarium interface set v1", Rev 1.5.1 (Gul commit `1e4a710`, read at `062c52b`). Master approved the direction on 2026-11-29 (Q1–Q6 and D7–D16 in the [Detailed SOT](../TODO-COCKPIT-OBSERVER-CONTRACT.md)). D52 answers which installation Gul binds (Q7). The frozen F1 Job, result and envelope schemas and the F3 consumer surface must not change, and older clients and controllers must keep working in both directions.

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

- **Header as the stored carrier.** §4.2 and §7.4 name `Aquarium-Context` as the I1 carrier. A header bypasses the closed frozen bodies and the capability gate, so an older controller would silently drop it, and D9 makes client headers advisory. The body field gives explicit version behavior; the header stays audit-only. TASK-052 states the difference to Gul.
- **Bare change marker.** A bare `{epoch, generation}` body would need no Gul mapping change but would cost the native `/v1` envelope its first exception. The enveloped marker keeps every `/v1` response in one shape, and Gul unwraps `data`.
- **Per-operation error scoping.** A per-operation error table would need extension keys that the closed manifest does not allow. The manifest-wide table is harmless for local-only operations, because they are never routed.
- **A new read-failure code.** A dedicated observer code would change the frozen error vocabulary. The D52 route classes observer-read `STORAGE_UNAVAILABLE` as `unavailable` instead, with the native wire unchanged.
- **Single-state lock filter.** The Detailed SOT proposed paging queued and granted lock requests separately. No consumer needs it, so one `active` meaning covers both lists, and each row's `state` separates holder from waiter.

Consequences:

- Gul must apply the recorded differences, listed in the Detailed SOT as E27-T1 items. Consumers gate opt-ins on advertised capabilities and never infer support from a rejection.
- Schema 14 is a one-way upgrade, and an older system controller appears `unavailable` to Gul until a separately authorized upgrade.
- The marker may advance spuriously, and corruption that surfaces as `INVALID_REQUEST` is misclassified; both are published limitations.
- Root callers through `sudo` lose socket access on macOS; the v0.1.2 release notes state it.
- The event allowlist must change with every new event kind, and coverage tests enforce this.

## Amendment (2026-12-11, D-CO-12)

TASK-049 counts commits, not broadcasts. A VM power observation that repeats the previous observation's power, configuration revision and VM UUID still commits and broadcasts, so internal subscribers wake as before. It does not advance the generation, because it changes only the observation revision and evidence digest, which no read-subset projection reads. Without this rule, every scheduler pass over a VM Job refused for host capacity would advance the marker about once per second with no visible change. The first observation and any change of power, configuration revision or VM UUID are counted, and the contract lists them as spurious advances. An inventory test pins the single uncounted call site and the files that read VM observations, so a new reader in the read subset reopens this decision.
