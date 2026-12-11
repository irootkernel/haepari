package managed

import (
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("Task049ChangeMarkerGrammar", ginkgo.Label("unit"), func() {
	epoch := strings.Repeat("0123456789abcdef", 2)

	ginkgo.It("accepts none and canonical epoch:generation values up to 2^64-1", func() {
		marker, none, err := ParseChangesAfter("none")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(none).To(gomega.BeTrue())
		gomega.Expect(marker).To(gomega.Equal(ChangeMarker{}))
		for value, generation := range map[string]uint64{
			epoch + ":0":                    0,
			epoch + ":1":                    1,
			epoch + ":18446744073709551615": 18446744073709551615,
		} {
			marker, none, err := ParseChangesAfter(value)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), value)
			gomega.Expect(none).To(gomega.BeFalse(), value)
			gomega.Expect(marker).To(gomega.Equal(ChangeMarker{Epoch: epoch, Generation: generation}), value)
			gomega.Expect(marker.String()).To(gomega.Equal(value))
			again, _, err := ParseChangesAfter(marker.String())
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(again).To(gomega.Equal(marker))
		}
	})

	ginkgo.It("refuses every non-canonical after value", func() {
		for _, value := range []string{
			"", "NONE", "None", " none", "none ", epoch, epoch + ":", epoch + ":01", epoch + ":-1", epoch + ":+1",
			epoch + ":1.0", epoch + ":1e3", epoch + ":18446744073709551616", epoch + ":" + strings.Repeat("1", 21),
			epoch[:31] + ":1", epoch + "a:1", strings.ToUpper(epoch) + ":1", epoch + ":1:2", epoch + ":1 ",
			epoch + ":١", ":1", "none:1",
		} {
			_, none, err := ParseChangesAfter(value)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid), value)
			gomega.Expect(none).To(gomega.BeFalse(), value)
		}
	})

	ginkgo.It("validates epochs and fixes the default and maximum wait", func() {
		gomega.Expect(ValidChangeEpoch(epoch)).To(gomega.BeTrue())
		for _, bad := range []string{"", epoch[:31], epoch + "0", strings.ToUpper(epoch), strings.Repeat("g", 32)} {
			gomega.Expect(ValidChangeEpoch(bad)).To(gomega.BeFalse(), bad)
		}
		gomega.Expect(DefaultChangesWait).To(gomega.Equal(25 * time.Second))
		gomega.Expect(MaxChangesWait).To(gomega.Equal(60 * time.Second))
		gomega.Expect(ControllerObservationCapability).To(gomega.Equal("controller-observation/v1"))
		gomega.Expect(Capabilities()).To(gomega.HaveLen(12))
		gomega.Expect(Capabilities()[10]).To(gomega.Equal(ControllerObservationCapability))
		gomega.Expect(Capabilities()[11]).To(gomega.Equal(ObserverProfileCapability))
	})

	ginkgo.It("mints a fresh 32-digit lowercase hex epoch", func() {
		seen := map[string]bool{}
		for range 64 {
			e, err := newChangeEpoch()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(ValidChangeEpoch(e)).To(gomega.BeTrue(), e)
			seen[e] = true
		}
		gomega.Expect(seen).To(gomega.HaveLen(64))
	})
})
