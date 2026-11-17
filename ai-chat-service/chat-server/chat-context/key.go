package chat_context

// servicePrefix隔离ai-chat产生的键，避免和KVStore中的其他业务键重名。
const servicePrefix = "ai_chat_service_"

// getCacheKey为Redis和KVStore生成完全相同的业务键。
// 因此切换缓存后端时，上层聊天逻辑不需要改变键名规则。
func getCacheKey(key string) string {
	return servicePrefix + key
}
