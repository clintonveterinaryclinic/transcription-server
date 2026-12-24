package util

import genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"

func ProblemToProblemList(prb *genutil.Problem) *genutil.ProblemList {
	probSlice := make([]*genutil.Problem, 1)
	probSlice[0] = prb
	return &genutil.ProblemList{
		Problems: probSlice,
	}
}
