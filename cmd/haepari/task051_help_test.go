package main

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// task051GoldenHelp is the v0.1.1 machine-help command list, in order. The
// v0.1.2 rows are appended after it without changing any of these entries.
var task051GoldenHelp = []commandHelp{
	{"help", "help --json"}, {"version", "version --json"}, {"capabilities", "capabilities --json"},
	{"doctor", "doctor --resource <id> --json"},
	{"doctor", "doctor --projection --section queue|retention [--resource <id>] [--cursor <cursor>] [--limit <1-20>] --json"},
	{"daemon run", "daemon run [--backend local] [--root <absolute-private-root>] [--config <private-file>] [--host-macos-guest-limit 1|2] [--global-limit <positive-integer>]"},
	{"service plan", "service plan --instance <id> --binary <absolute-path> --root <private-root> [--global-limit <positive-integer>] [--host-macos-guest-limit 1|2] --json"},
	{"service plan --release", "service plan --release --instance <id> --binary <absolute-path> --root <private-root> [--global-limit <positive-integer>] [--host-macos-guest-limit 1|2] --json"},
	{"service install", "service install --plan-file <json> --json"},
	{"service uninstall", "service uninstall --plan-file <json> --json"},
	{"runner start", "runner start --request <absolute-request.json> [--json]"},
	{"runner inspect", "runner inspect --request <absolute-request.json> [--json]"},
	{"runner watch", "runner watch --request <absolute-request.json> [--json]"},
	{"runner cancel", "runner cancel --request <absolute-request.json> [--json]"},
	{"resource register", "resource register --file <json> --json"},
	{"resource inspect", "resource inspect <id> --json"},
	{"resource pause", "resource pause <id> --expected-revision <n> [--expected-config-revision <n> --expected-lease-generation <n>] [--request-key <key>] [--reason <text>] --json"},
	{"resource resume", "resource resume <id> --expected-revision <n> [--expected-config-revision <n> --expected-lease-generation <n>] [--request-key <key>] --json"},
	{"resource update", "resource update --file <lock-or-vm-json> --expected-revision <n> [--expected-availability-revision <n> (required for VM)] --json"},
	{"resource remove", "resource remove <lock-id> --expected-revision <n> --json (idle advisory locks only; local and VM removal unsupported)"},
	{"resource recover", "resource recover <id> --plan [--action recollect|dispose|attest-guest-stopped|attest-power-stopped] [--job-id <recollect-job-id>] --json | --plan-token <token> --request-key <key> [--evidence-file <json>] --json"},
	{"job recover", "job recover <id> --plan [--action reconcile|attest-stopped|attest-no-start] --json | --plan-token <token> --request-key <key> [--evidence-file <json>] --json"},
	{"resources list", "resources list [--cursor <cursor>] [--limit <1-100>] --json"},
	{"jobs list", "jobs list [--resource <id>] [--state <state>] [--cursor <cursor>] [--limit <1-100>] --json"},
	{"submit", "submit --spec <json> --request-key <key> --json; omitted active phase budgets come from the accepted configuration"},
	{"run", "run --spec <json> --request-key <key> [--json]; omitted active phase budgets come from the accepted configuration"},
	{"inspect", "inspect <job-id> --json"},
	{"manual complete", "manual complete <job-id> --input <json> --expected-revision <n> --json"},
	{"wait", "wait <job-id> [--timeout <duration up to 24h>] --json"},
	{"events", "events <job-id> [--after <cursor>] [--limit <1-1000>] [--follow] --json"},
	{"logs", "logs <job-id> [--after <offset>] [--identity <id>] [--follow] [--json]"},
	{"cancel", "cancel <job-id> --expected-revision <n> [--request-key <key>] --json"},
	{"export", "export <job-id> --to <absolute-directory> [--json]"},
	{"purge", "purge <job-id> --expected-revision <n> --json"},
	{"lock acquire", "lock acquire <resource-id> --request-key <key> --holder <label> [--queue-seconds <n>] [--wait] [--timeout <duration>] --json"},
	{"lock wait", "lock wait <ticket-id> [--timeout <duration>] --json"},
	{"lock renew", "lock renew <ticket-id> --json"},
	{"lock keepalive", "lock keepalive <ticket-id> --json"},
	{"lock release", "lock release <ticket-id> [--force --reason <text>] --json"},
	{"lock cancel", "lock cancel <ticket-id> [--force --reason <text>] --json"},
	{"locks list", "locks list [--lock <resource-id>] [--cursor <cursor>] [--limit <1-100>] --json"},
	{"service relocate plan", "service relocate plan --source-plan <source-service-plan> --target-plan <target-service-plan> --backup-dir <absolute-private-backup-directory> --json"},
	{"service relocate apply", "service relocate apply --plan-file <relocation-plan> --json"},
	{"service relocate status", "service relocate status --plan-file <relocation-plan> --json"},
	{"service relocate rollback", "service relocate rollback --plan-file <relocation-plan> --json"},
}

// task051AddedHelp lists each v0.1.2 row and the existing command it follows.
var task051AddedHelp = []struct {
	row       commandHelp
	following string
}{
	{commandHelp{"submit", "submit --spec <json> --request-key <key> --context-ref <ref> [--context-ref <ref>]... --json; at most 16 refs; requires attribution/v1"}, "submit"},
	{commandHelp{"run", "run --spec <json> --request-key <key> --context-ref <ref> [--context-ref <ref>]... [--json]; at most 16 refs; requires attribution/v1"}, "run"},
	{commandHelp{"lock acquire", "lock acquire <resource-id> --request-key <key> --holder <label> --context-ref <ref> [--context-ref <ref>]... [--queue-seconds <n>] [--wait] [--timeout <duration>] --json; at most 16 refs; requires attribution/v1"}, "lock acquire"},
	{commandHelp{"jobs list", "jobs list [--resource <id>] [--active] [--attribution] [--cursor <cursor>] [--limit <1-100>] --json; --active excludes --state; --active/--attribution require observer-reads/v1"}, "jobs list"},
	{commandHelp{"inspect", "inspect <job-id> --attribution --json; --attribution requires observer-reads/v1"}, "inspect"},
	{commandHelp{"locks list", "locks list [--lock <resource-id>] [--active] [--attribution] [--cursor <cursor>] [--limit <1-100>] --json; --active/--attribution require observer-reads/v1"}, "locks list"},
	{commandHelp{"changes wait", "changes wait [--after none|<epoch>:<generation>] [--timeout <duration up to 60s>] --json; requires controller-observation/v1"}, "wait"},
}

func task051HelpCommands() []commandHelp {
	var out, diag bytes.Buffer
	gomega.Expect(run([]string{"help", "--json"}, &out, &diag)).To(gomega.Equal(0))
	gomega.Expect(diag.String()).To(gomega.BeEmpty())
	var response client.Envelope
	gomega.Expect(json.Unmarshal(out.Bytes(), &response)).To(gomega.Succeed())
	var help struct {
		Commands []commandHelp `json:"commands"`
	}
	gomega.Expect(json.Unmarshal(response.Data, &help)).To(gomega.Succeed())
	return help.Commands
}

var _ = ginkgo.Describe("Task051MachineHelp", ginkgo.Label("unit"), func() {
	ginkgo.It("appends each v0.1.2 row once, right after the existing row of the same command", func() {
		commands := task051HelpCommands()
		gomega.Expect(commands).To(gomega.HaveLen(len(task051GoldenHelp) + len(task051AddedHelp)))
		gomega.Expect(commands).To(gomega.HaveLen(52))
		for _, added := range task051AddedHelp {
			index := -1
			for i, command := range commands {
				if command == added.row {
					gomega.Expect(index).To(gomega.Equal(-1), "duplicate row %q", added.row.Name)
					index = i
				}
			}
			gomega.Expect(index).To(gomega.BeNumerically(">", 0), "missing row %q", added.row.Name)
			previous := commands[index-1]
			gomega.Expect(previous.Name).To(gomega.Equal(added.following))
			gomega.Expect(task051GoldenHelp).To(gomega.ContainElement(previous))
		}
	})

	ginkgo.It("keeps every v0.1.1 row byte-identical and in order", func() {
		var remaining []commandHelp
		for _, command := range task051HelpCommands() {
			isAdded := false
			for _, added := range task051AddedHelp {
				isAdded = isAdded || command == added.row
			}
			if !isAdded {
				remaining = append(remaining, command)
			}
		}
		gomega.Expect(remaining).To(gomega.Equal(task051GoldenHelp))
		gomega.Expect(task051GoldenHelp).To(gomega.HaveLen(45))
	})

	ginkgo.It("lists changes wait in the top-level usage line", func() {
		var out, diag bytes.Buffer
		gomega.Expect(run(nil, &out, &diag)).To(gomega.Equal(2))
		gomega.Expect(out.String()).To(gomega.BeEmpty())
		usage := strings.TrimSuffix(diag.String(), "\n")
		gomega.Expect(usage).NotTo(gomega.ContainSubstring("\n"))
		gomega.Expect(usage).To(gomega.HavePrefix("usage: haepari "))
		gomega.Expect(usage).To(gomega.ContainSubstring(" | wait | changes wait | events | "))
	})
})
