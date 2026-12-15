package mysql

import (
	"strings"
	"testing"

	"github.com/GlassJob/job-center/internal/model"
)

func TestExecutionStatusCondSeparatesNoneFromFailed(t *testing.T) {
	noneSQL, noneArgs := executionStatusCond(model.TriggerNoExecution)
	if strings.Contains(noneSQL, "e.status = ?") || len(noneArgs) != 0 {
		t.Fatalf("NONE 不应按某个执行状态等值匹配，got %q args=%v", noneSQL, noneArgs)
	}
	if !strings.Contains(noneSQL, "e.id IS NULL") {
		t.Fatalf("NONE 应匹配没有执行记录的触点，got %q", noneSQL)
	}

	failedSQL, failedArgs := executionStatusCond(model.ExecStatusFailed)
	if failedSQL != "e.status = ?" || len(failedArgs) != 1 || failedArgs[0] != model.ExecStatusFailed {
		t.Fatalf("FAILED 应只匹配失败执行，got %q args=%v", failedSQL, failedArgs)
	}
	if strings.Contains(failedSQL, "IS NULL") {
		t.Fatal("FAILED 不应包含无执行条件")
	}

	emptySQL, emptyArgs := executionStatusCond("  ")
	if emptySQL != "" || emptyArgs != nil {
		t.Fatalf("空白筛选应不追加条件，got %q args=%v", emptySQL, emptyArgs)
	}

	trimmedSQL, trimmedArgs := executionStatusCond("  " + model.TriggerNoExecution + "  ")
	if trimmedSQL != noneSQL || len(trimmedArgs) != 0 {
		t.Fatalf("NONE 应忽略首尾空白，got %q", trimmedSQL)
	}
}
