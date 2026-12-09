package jobtraits

import "github.com/GlassJob/job-center/pkg/protocol"

const (
	ScopeFull        = "full"
	ScopeIncremental = "incremental"
	ScopeMixed       = "mixed"

	CompensationNone    = "none"
	CompensationBuiltin = "builtin"

	MaxTimeoutSeconds = 604800

	CodeInvalidTraits   = "INVALID_JOB_TRAITS"
	CodeTraitsConflict  = "JOB_TRAITS_INSTANCE_CONFLICT"
	CodeInvalidTimeout  = "INVALID_TIMEOUT"
	CodeTimeoutConflict = "TIMEOUT_INSTANCE_CONFLICT"

	MisfireSkip     = "SKIP"
	MisfireFireOnce = "FIRE_ONCE"
)

// Parsed 是一次注册里、单个任务解析后的声明。TimeoutOK 为 false 时该实例不参与超时投票。
type Parsed struct {
	DataScope    *string
	Compensation *string
	Cancellable  *bool
	Timeout      uint
	TimeoutOK    bool
	Warnings     []string
}

func Parse(traits *protocol.JobTraits, timeoutSeconds int) Parsed {
	out := Parsed{TimeoutOK: true}
	if timeoutSeconds < 0 || timeoutSeconds > MaxTimeoutSeconds {
		out.TimeoutOK = false
		out.Warnings = append(out.Warnings, "timeout_seconds out of range")
	} else {
		out.Timeout = uint(timeoutSeconds)
	}
	if traits == nil {
		return out
	}
	if traits.DataScope != "" {
		switch traits.DataScope {
		case ScopeFull, ScopeIncremental, ScopeMixed:
			v := traits.DataScope
			out.DataScope = &v
		default:
			out.Warnings = append(out.Warnings, "invalid data_scope")
		}
	}
	if traits.Compensation != "" {
		switch traits.Compensation {
		case CompensationNone, CompensationBuiltin:
			v := traits.Compensation
			out.Compensation = &v
		default:
			out.Warnings = append(out.Warnings, "invalid compensation")
		}
	}
	if traits.Cancellable != nil {
		v := *traits.Cancellable
		out.Cancellable = &v
	}
	return out
}

// CompensationPolicy 补偿达成一致时的错过策略和最大重试。ok 为 false 表示未声明。
func CompensationPolicy(compensation string) (misfire string, maxRetries uint, ok bool) {
	switch compensation {
	case CompensationBuiltin:
		return MisfireFireOnce, 3, true
	case CompensationNone:
		return MisfireSkip, 0, true
	default:
		return "", 0, false
	}
}

func LocksConcurrency(scope string) bool {
	return scope == ScopeIncremental || scope == ScopeMixed
}
