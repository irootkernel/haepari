# Development and rollout handoffs

- [Haepari implementation prompt](implementation-prompt.md) starts the independent product implementation.
- [Haepari to Aquarium](haepari-to-aquarium.md) defines the exact producer completion packet.
- [TASK-028 producer handoff](../records/TASK-028-producer-handoff.md) is the historical v0.1.0 producer record. The templates in this directory stay templates.
- [v0.1.1 Aquarium adoption handoff](v0.1.1-aquarium-adoption.md) owns the candidate packet requirements, current consumer comparison, external-reference inventory and later official cutover/rollback gates.
- [v0.1.2 observer consumer handoff](v0.1.2-observer-consumers.md) owns the consumer-owned observer-contract requests to Gul, Mulgae and project wrappers, the interface-set Rev 1.5.1 dispositions and the K5 evidence map. Preparing it sends nothing.
- [Producer completion report template](producer-completion-template.md) defines the response expected for each external adoption task.
- [Aquarium adoption copy](../aquarium-adoption.md) gives the coordination order.
- [External requests](../to-external.md) lists the changes Haepari needs from Aquarium and Mulgae; they are applied by those repositories' owners.

The nine files in `../rollout-requests/` are unsent request drafts. Fill exact recipient identity, Haepari release/capabilities, accepted pilot/profile contract and the current request revision only after they exist. Do not send placeholders or assume product names are registered Sorage slugs.

Sending, reading, revising and accepting use Sorage's current native paired skill and observed machine output. There is no invented send syntax, delivery ID or outbox state in this package.
