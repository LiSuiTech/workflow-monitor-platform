package biz

import "context"

func SetTrainingFetchObjectForTest(fn func(context.Context, string) ([]byte, error)) {
	if fn != nil {
		trainingFetchObject = fn
	}
}

func TrainingFetchObjectForTest() func(context.Context, string) ([]byte, error) {
	return trainingFetchObject
}
