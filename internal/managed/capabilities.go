package managed

// ObserverReadsCapability advertises the opt-in attribution projections and the
// active filters on Job and lock lists.
const ObserverReadsCapability = "observer-reads/v1"

// ObserverProfileCapability advertises Describe, the operation manifest, the
// peer check and the client-header audit.
const ObserverProfileCapability = "observer-profile/v1"

func Capabilities() []string {
	return []string{"managed-execution/v1", "durable-observation/v1", "advisory-lock/v1", "managed-recovery/v1", "artifact-delivery/v1", "evidence-retention/v1", "job-evidence-recovery/v1", "persistent-guest-identity/v1", ContextRefsCapability, ObserverReadsCapability, ControllerObservationCapability, ObserverProfileCapability}
}
