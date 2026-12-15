# Changelog

## v0.1.2 - 2026-12-16

### Added

- Record optional context references on Job submissions and lock acquisitions through repeatable `--context-ref` and the CLI-only `AQUARIUM_CONTEXT`, gated on `attribution/v1`, outside every identity digest and first-writer-wins on replay. Storage migrates to private schema 14; earlier releases refuse the migrated store, so keep a backup before upgrading if a downgrade may be needed.
- Show the submitted suite and recorded context references in `jobs list --attribution` and `inspect --attribution`, and the context references in `locks list --attribution`; list only current Jobs (not finished) or lock requests (queued or granted) with `--active`, in bounded pages with stable cursors that do not walk ended history. Both require `observer-reads/v1` and the matching `attribution=1` or `active=1` query keys; responses without them are unchanged.
- Add `haepari changes wait` and `GET /v1/changes/wait`, a controller-wide blocking change marker of a per-process epoch and a commit generation, gated on `controller-observation/v1`. A restart changes the epoch, a timeout returns the unchanged marker, and the marker carries no data, history or progress authority.
- Publish a read-only observer profile, gated on `observer-profile/v1`: `GET /aquarium/v1/describe` and `GET /aquarium/v1/operations`, with an embedded operation manifest and JSON Schema contract that are also shipped in the archive under `observer/`, and a bounded private audit file of advisory Aquarium client headers that grants or restricts nothing.

### Changed

- Refuse control-socket connections from a different user on macOS, including root callers through `sudo` that file permissions previously admitted, as the architecture's peer-ownership requirement specifies.
- The reference project wrapper passes its Git project ref to Haepari through `AQUARIUM_CONTEXT` on its `submit` child only; an unknown ref never blocks submission. Machine-readable help lists the observer flags and `haepari changes wait`.

## v0.1.1 - 2026-11-18

### Added

- Add offline installation relocation and rollback with verified backups, durable recovery and preserved history and evidence.

### Changed

- Allow the private native default home in new release-service plans while preserving development-home isolation and legacy saved-plan validation.
- Pin developer Go, CPython and uv through one manifest and an explicit user-cache bootstrap; group dependency preparation, formatting, static/build checks and documentation generation under test preparation and carry portable toolchain snapshots and verified build metadata with examples and release archives.

### Fixed

- Identify the failed Job, validation stage and safe cause category in supplementary recovery refusals without exposing raw backend errors or changing error/exit/retry semantics.
- Export immutable results, gaps and verified files when an explicitly uncollected guest log has no host file or durable binding; continue refusing lost, changed or unexplained evidence.
- Bind new guest preparations to descriptor-observed volume UUID, 64-bit file ID and creation time using new guest/control/recovery contracts and explicit capabilities; preserve historical wire bytes, digests and replay, verify original evidence before cross-boot recovery, and reject replaced or legacy unidentified objects.
- Allow a resource recollect plan to select one owned retained Job with `--job-id`, preserving target-bound replay, finite deadlines and global safety fences while unresolved peers continue to block reuse.
- Keep VM Job recovery plans stable across observation-only SSH measurements while retaining audit history and revision, lease, ownership and native-evidence fences, preserving historical `haepari.recovery-plan/v4` plans and using v5 for prepared identities without allowing operator attestation to produce PASS.

## v0.1.0 - 2026-10-22

### Added

- Support automatic Jobs and manual Jobs with recorded human observations on macOS arm64 local resources and one already-running registered persistent UTM macOS VM, without issuing VM power commands.
- Provide closed, versioned JSON contracts and explicit workload, evidence, cleanup and final-verdict reporting for CLI integrations.
- Seal selected-file inputs and raw environment profiles, with reusable project-test helpers and a separate guarded guest entrypoint.
- Persist FIFO queues, capacity leases, immutable request keys and terminal results, with same-key replay, blocking observation and explicit cancellation.
- Supervise workloads independently of callers, reconnect to original executions after SSH or controller interruption, and require proof-bound recovery before reusing uncertain resources.
- Collect bounded logs and hashed artifacts with paged reads, explicit evidence gaps, verified export and retention/purge guards that preserve protected evidence and admission identities.
- Coordinate cooperating tools with durable advisory locks, bounded renewal and expiry, and read-only nested-borrower validation.
- Expose bounded controller configuration, resource-readiness checks and queue/retention diagnostics while preserving occupied or quarantined resources when execution or cleanup is uncertain.
- Ship a checksummed macOS arm64 archive with a standalone ad-hoc-signed executable, the `use-haepari` skill, portable examples, a complete-tree verifier, the MIT license, applicable third-party notices and explicit per-user release-service setup.
