package chat_context

const (
	// answerKeyPrefix和vectorKeyPrefix把同一问题的回答与向量放在两个命名空间，
	// 避免两条记录使用完全相同的物理key。
	answerKeyPrefix = "qa:answer:"
	vectorKeyPrefix = "qa:vector:"
)

func getAnswerKey(question string) string {
	return answerKeyPrefix + question
}

func getVectorKey(question string) string {
	return vectorKeyPrefix + question
}
