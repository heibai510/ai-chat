package ai_chat_service

import (
	"ai-chat-backend/pkg/config"
	grpc_client "ai-chat-backend/services/grpc-client"
	"sync"
)

var pool grpc_client.ClientPool
var once sync.Once

type client struct {
	grpc_client.DefaultClient
}
//获取连接池函数
func GetAiChatServiceClientPool() grpc_client.ClientPool {
	once.Do(func() {		//只初始化一次
		cnf := config.GetConfig()	//读取全局配置
		c := &client{}			//创建客户端对象
		pool = c.GetPool(cnf.DependOn.AiChatService.Address)	//创建连接池
	})
	return pool
}
