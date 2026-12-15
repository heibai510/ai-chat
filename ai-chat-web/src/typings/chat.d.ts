declare namespace Chat {

	interface Chat {
		dateTime: string
		text: string
		inversion?: boolean
		error?: boolean
		loading?: boolean
		source?: 'cache' | 'llm' | 'system' | 'stopped'
		savedTokens?: number
		totalTokens?: number
		requestOptions: { prompt: string }
	}

	interface History {
		title: string
		isEdit: boolean
		uuid: number
	}

	interface ChatState {
		active: number | null
		history: History[]
		chat: { uuid: number; data: Chat[] }[]
	}

	type StreamEventType = 'start' | 'reasoning' | 'delta' | 'usage' | 'done'

	interface StreamEvent {
		type: StreamEventType
		id: string
		source?: 'cache' | 'llm' | 'system'
		role?: string
		delta?: string
		finishReason?: string
		promptTokens?: number
		completionTokens?: number
		totalTokens?: number
		savedTokens?: number
	}
}
