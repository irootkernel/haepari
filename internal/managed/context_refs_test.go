package managed

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

func maximalContextRef(i int) string {
	ref := fmt.Sprintf("aq:a%31s:c%31s:E%02d", "", "", i)
	ref = strings.ReplaceAll(ref, " ", "b")
	return ref + strings.Repeat("f", MaxContextRefBytes-len(ref))
}

var _ = ginkgo.Describe("ContextRefsGrammar", ginkgo.Label("unit"), func() {
	ginkgo.It("accepts the shared vectors and exactly 256 bytes", func() {
		for _, ref := range []string{
			"aq:git:repo:def1d916fe498a7319bc673ab7ab69b8e31e6404cdaa56222bd5ea613a920ac4",
			"aq:git:worktree:af0505fdc612ecfe26f0a012a3955d641b8851a8f20eec2173e04537937331b1",
			"aq:gaori:run:20261129T014755-001",
			"aq:mulgae:run:r_0190a3d6-1111-7222-8333-944455556666",
			"aq:haepari:job:job-1",
			maximalContextRef(0),
		} {
			gomega.Expect(ValidContextRef(ref)).To(gomega.BeTrue(), ref)
		}
		gomega.Expect(maximalContextRef(0)).To(gomega.HaveLen(MaxContextRefBytes))
	})
	ginkgo.It("rejects malformed and oversized refs", func() {
		for _, ref := range []string{
			"aq:git:repo:" + strings.Repeat("a", MaxContextRefBytes-len("aq:git:repo:")+1),
			"", "aq:Git:repo:x", "aq:git::x", "aq:git:repo:-x", "/Users/x/.git",
			"aq:git:repo:café", "aq:git:repo:a\x00b", "aq:git:repo:abc\n", "aq:git:repo", "aq:git:repo:a b",
		} {
			gomega.Expect(ValidContextRef(ref)).To(gomega.BeFalse(), fmt.Sprintf("%q", ref))
		}
	})
	ginkgo.It("validates lists with nil as absent", func() {
		gomega.Expect(ValidateContextRefs(nil)).To(gomega.Succeed())
		gomega.Expect(ValidateContextRefs([]string{})).To(gomega.MatchError(ErrInvalid))
		gomega.Expect(ValidateContextRefs([]string{"aq:git:repo:a", "aq:git:repo:a"})).To(gomega.MatchError(ErrInvalid))
		gomega.Expect(ValidateContextRefs([]string{"aq:git:repo:a", "bad"})).To(gomega.MatchError(ErrInvalid))
		var seventeen []string
		for i := 0; i < MaxContextRefs+1; i++ {
			seventeen = append(seventeen, fmt.Sprintf("aq:git:repo:r%d", i))
		}
		gomega.Expect(ValidateContextRefs(seventeen[:MaxContextRefs])).To(gomega.Succeed())
		gomega.Expect(ValidateContextRefs(seventeen)).To(gomega.MatchError(ErrInvalid))
	})
})

var _ = ginkgo.Describe("ContextRefsDecode", ginkgo.Label("unit"), func() {
	ginkgo.It("keeps an absent field distinct from null and []", func() {
		refs, err := DecodeContextRefs(nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.BeNil())
		var seventeen []string
		for i := 0; i < MaxContextRefs+1; i++ {
			seventeen = append(seventeen, fmt.Sprintf("%q", fmt.Sprintf("aq:git:repo:r%d", i)))
		}
		for _, raw := range []string{
			`null`, ` null `, `[]`, `"aq:git:repo:a"`, `{}`, `[1]`, `[null]`, `[["aq:git:repo:a"]]`, `[{"ref":"aq:git:repo:a"}]`,
			"[" + strings.Join(seventeen, ",") + "]", `["aq:git:repo:a","aq:git:repo:a"]`, `["bad"]`, `[""]`, `["aq:git:repo:a",]`,
		} {
			refs, err := DecodeContextRefs(json.RawMessage(raw))
			gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue(), raw)
			gomega.Expect(refs).To(gomega.BeNil(), raw)
		}
	})
	ginkgo.It("decodes JSON escapes and sixteen maximal refs in order", func() {
		escaped := `["aq:git:repo:` + "\\" + `u0061bc"]`
		gomega.Expect(escaped).To(gomega.ContainSubstring(`a`))
		refs, err := DecodeContextRefs(json.RawMessage(escaped))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.Equal([]string{"aq:git:repo:abc"}))
		var want []string
		for i := 0; i < MaxContextRefs; i++ {
			want = append(want, maximalContextRef(i))
		}
		raw, err := json.Marshal(want)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		refs, err = DecodeContextRefs(append([]byte(" "), raw...))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.Equal(want))
	})
})
