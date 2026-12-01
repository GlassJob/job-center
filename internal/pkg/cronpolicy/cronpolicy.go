package cronpolicy

import "fmt"

const (
	ActionNone      = "none"
	ActionInit      = "init"
	ActionKeep      = "keep"
	ActionOverwrite = "overwrite"
	ActionConflict  = "conflict"

	CodeConflict         = "DEFAULT_CRON_CONFLICT"
	CodeInstanceConflict = "DEFAULT_CRON_INSTANCE_CONFLICT"
)

// Decision 描述一次注册对 default 排班 cron 的处理。
type Decision struct {
	Action      string
	WarningCode string
	Message     string
	Overwritten bool
}

// Consensus 返回在线实例非空声明的一致值。conflict=true 表示存在多个不同声明。
func Consensus(onlineDeclared []string) (value string, conflict bool) {
	seen := map[string]struct{}{}
	for _, v := range onlineDeclared {
		if v == "" {
			continue
		}
		seen[v] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return "", false
	case 1:
		for v := range seen {
			return v, false
		}
	default:
		return "", true
	}
	return "", false
}

// Decide 根据开关、生效 cron、本实例声明和全部在线声明决定是否初始化或覆盖。
// declared 为空表示本次注册未带合法 default_cron。
func Decide(priority bool, effective, declared string, onlineDeclared []string) Decision {
	if declared == "" {
		return Decision{Action: ActionNone}
	}
	if effective == "" {
		return Decision{Action: ActionInit}
	}
	if _, instConflict := Consensus(onlineDeclared); instConflict {
		return Decision{
			Action:      ActionConflict,
			WarningCode: CodeInstanceConflict,
			Message:     fmt.Sprintf("online instances declared different default_cron; not overwritten (reported=%q effective=%q)", declared, effective),
		}
	}
	if declared == effective {
		return Decision{Action: ActionKeep}
	}
	if !priority {
		return Decision{
			Action:      ActionConflict,
			WarningCode: CodeConflict,
			Message:     fmt.Sprintf("schedule default cron in db=%q reported=%q; not overwritten", effective, declared),
		}
	}
	return Decision{Action: ActionOverwrite, Overwritten: true}
}
