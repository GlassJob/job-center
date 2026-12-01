package service

import (
	"encoding/json"
	"errors"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/jobmeta"
)

func validateJobParams(job *model.Job, params json.RawMessage) error {
	if job == nil {
		return nil
	}
	if err := jobmeta.ValidateParamsMap(job.ParamsSchema, params); err != nil {
		if errors.Is(err, jobmeta.ErrParamsInvalid) {
			return Invalidf("参数不符合 params_schema：%s", err.Error())
		}
		return Invalidf("参数：%s", err.Error())
	}
	return nil
}

func validateJobDefaultParams(job *model.Job, params *map[string]any) error {
	if params == nil {
		return nil
	}
	raw, err := json.Marshal(*params)
	if err != nil {
		return Invalidf("默认参数")
	}
	return validateJobParams(job, raw)
}

func ptrBool(v bool) *bool { return &v }

func ptrNonEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
