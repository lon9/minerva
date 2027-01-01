package application

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// sizingFlags holds the scaling and resource flags shared by `applications
// create` and `applications update`.
type sizingFlags struct {
	minReplicas, maxReplicas, targetUtilization int32
	metric                                      string
	cpuRequest, memoryRequest                   string
	cpuLimit, memoryLimit                       string
}

func (s *sizingFlags) register(cmd *cobra.Command) {
	s.registerScaling(cmd)
	s.registerResources(cmd)
}

func (s *sizingFlags) registerScaling(cmd *cobra.Command) {
	cmd.Flags().Int32Var(&s.minReplicas, "min-replicas", 0, "lowest replica count, at least 1 (scaling flags must be given together)")
	cmd.Flags().Int32Var(&s.maxReplicas, "max-replicas", 0, "highest replica count, at least --min-replicas")
	cmd.Flags().StringVar(&s.metric, "scaling-metric", "", "resource the autoscaler follows: cpu or memory")
	cmd.Flags().Int32Var(&s.targetUtilization, "target-utilization", 0, "target average utilization percentage, 1-100")
}

// registerResources registers only the resource flags, for commands whose
// workload has no autoscaling (a Job).
func (s *sizingFlags) registerResources(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.cpuRequest, "cpu-request", "", "guaranteed CPU per replica, e.g. 250m")
	cmd.Flags().StringVar(&s.memoryRequest, "memory-request", "", "guaranteed memory per replica, e.g. 128Mi")
	cmd.Flags().StringVar(&s.cpuLimit, "cpu-limit", "", "CPU ceiling per replica, e.g. 500m")
	cmd.Flags().StringVar(&s.memoryLimit, "memory-limit", "", "memory ceiling per replica, e.g. 256Mi")
}

var scalingFlagNames = []string{"min-replicas", "max-replicas", "scaling-metric", "target-utilization"}

// scaling returns nil when no scaling flag was given so the server keeps (or
// defaults) the policy. The policy is replaced as a whole, so a partial set of
// flags would zero the rest; require all four instead.
func (s *sizingFlags) scaling(cmd *cobra.Command) (*applicationv1.ScalingPolicy, error) {
	var given, missing []string
	for _, n := range scalingFlagNames {
		if cmd.Flags().Changed(n) {
			given = append(given, "--"+n)
		} else {
			missing = append(missing, "--"+n)
		}
	}
	if len(given) == 0 {
		return nil, nil
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("scaling flags must be given together: missing %s", strings.Join(missing, ", "))
	}
	var metric applicationv1.ScalingMetric
	switch strings.ToLower(s.metric) {
	case "cpu":
		metric = applicationv1.ScalingMetric_SCALING_METRIC_CPU
	case "memory":
		metric = applicationv1.ScalingMetric_SCALING_METRIC_MEMORY
	default:
		return nil, fmt.Errorf("unknown --scaling-metric %q: want cpu or memory", s.metric)
	}
	return &applicationv1.ScalingPolicy{
		MinReplicas: s.minReplicas, MaxReplicas: s.maxReplicas, Metric: metric, TargetUtilization: s.targetUtilization,
	}, nil
}

// resources returns nil when no resource flag was given.
func (s *sizingFlags) resources() *applicationv1.ResourceRequirements {
	if s.cpuRequest == "" && s.memoryRequest == "" && s.cpuLimit == "" && s.memoryLimit == "" {
		return nil
	}
	return &applicationv1.ResourceRequirements{
		Requests: &applicationv1.ResourceQuantities{Cpu: s.cpuRequest, Memory: s.memoryRequest},
		Limits:   &applicationv1.ResourceQuantities{Cpu: s.cpuLimit, Memory: s.memoryLimit},
	}
}

// gitFlags holds the Git-push build flags of `applications update` (ADR-0084).
type gitFlags struct {
	url, branch, builder, credential, contextDir, dockerfile string
	autoBuild                                                bool
}

const autoBuildFlag = "auto-build"

var gitFlagNames = []string{"git-url", "git-branch", "git-builder", "git-credential", "git-context-dir", "git-dockerfile", autoBuildFlag}

func (g *gitFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&g.url, "git-url", "", "Git repository to build on push, https:// or ssh:// (git flags replace the settings as a whole); optional with a GitHub App --git-credential, which names the repository")
	cmd.Flags().StringVar(&g.branch, "git-branch", "", "branch whose pushes trigger a Build (required with --git-url)")
	cmd.Flags().StringVar(&g.builder, "git-builder", "", "build tool: buildpacks (default) or buildkit; arm64 clusters support only buildkit, which is then the default")
	cmd.Flags().StringVar(&g.credential, "git-credential", "", "GitCredential used to clone a private repository; a GitHub App credential also supplies the repository URL")
	cmd.Flags().StringVar(&g.contextDir, "git-context-dir", "", "directory inside the repository to build, e.g. services/api (default: the repository root)")
	cmd.Flags().StringVar(&g.dockerfile, "git-dockerfile", "", "Dockerfile to build, as a path from the repository root, e.g. deploy/Dockerfile.api; needs --git-builder buildkit (default: <context dir>/Dockerfile)")
	cmd.Flags().BoolVar(&g.autoBuild, autoBuildFlag, true, "build on push; --auto-build=false keeps the settings but stops building (given alone, it changes only this)")
}

// togglesOnly reports that --auto-build is the one git flag given: it then
// changes the stored settings instead of replacing them.
func (g *gitFlags) togglesOnly(cmd *cobra.Command) bool {
	for _, n := range gitFlagNames {
		if cmd.Flags().Changed(n) != (n == autoBuildFlag) {
			return false
		}
	}
	return true
}

// toggled is app's stored settings with enabled set from --auto-build.
func (g *gitFlags) toggled(app *applicationv1.Application) (*applicationv1.AutoBuildSettings, error) {
	stored := app.GetAutoBuild()
	if stored.GetUrl() == "" {
		return nil, fmt.Errorf("the Application has no Git settings: give --git-url (or a GitHub App --git-credential) and --git-branch")
	}
	settings := proto.Clone(stored).(*applicationv1.AutoBuildSettings)
	settings.Enabled = g.autoBuild
	return settings, nil
}

// settings returns nil when no git flag was given so the server keeps the
// current settings. The settings are replaced as a whole, so the repository and
// branch must always accompany any other git flag.
func (g *gitFlags) settings(cmd *cobra.Command) (*applicationv1.AutoBuildSettings, error) {
	var given bool
	for _, n := range gitFlagNames {
		given = given || cmd.Flags().Changed(n)
	}
	if !given {
		return nil, nil
	}
	// A GitHub App credential selects its repository, so --git-credential can stand in for --git-url.
	if (g.url == "" && g.credential == "") || g.branch == "" {
		return nil, fmt.Errorf("--git-branch and --git-url (or a GitHub App --git-credential) are required whenever a git flag is given")
	}
	return &applicationv1.AutoBuildSettings{Enabled: g.autoBuild, Url: g.url, Builder: g.builder, Branch: g.branch, CredentialRef: g.credential, ContextDir: g.contextDir, DockerfilePath: g.dockerfile}, nil
}
