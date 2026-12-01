package kvstore

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPoolSize     = 8                      // 配置未指定时，最多建立8条TCP连接。
	defaultDialTimeout  = 500 * time.Millisecond // 新建连接的默认超时时间。
	defaultReadTimeout  = time.Second            // 读取一条完整响应的默认超时时间。
	defaultWriteTimeout = time.Second            // 发送一条完整命令的默认超时时间。
	defaultPoolWait     = 500 * time.Millisecond // 连接池繁忙时的默认等待时间。
	maxKeyBytes         = 1024                   // 与KVStore服务端保持一致的键长度上限。
	maxValueBytes       = 64 * 1024              // 与KVStore服务端保持一致的值长度上限。
)

// ErrNil表示KVStore返回空批量字符串，也就是指定的键不存在。
var ErrNil = errors.New("kvstore: key does not exist")

// Config描述KVStore地址、连接池大小以及各阶段超时时间。
type Config struct {
	Host            string        // KVStore监听地址。
	Port            int           // KVStore监听端口。
	PoolSize        int           // 连接池允许同时存在的最大连接数。
	DialTimeout     time.Duration // 建立TCP连接的超时时间。
	ReadTimeout     time.Duration // 等待响应的超时时间。
	WriteTimeout    time.Duration // 发送命令的超时时间。
	PoolWaitTimeout time.Duration // 所有连接都忙时等待空闲连接的超时时间。
}

// Pool是所有聊天请求共享的有界TCP连接池。
type Pool struct {
	addr            string           // 由主机和端口组成的目标地址。
	idle            chan *connection // 保存当前没有被命令占用的连接。
	openSlots       chan struct{}    // 记录已创建或正在创建的连接数量，并用容量限制上限。
	dialTimeout     time.Duration    // 建立连接超时时间。
	readTimeout     time.Duration    // 读取响应超时时间。
	writeTimeout    time.Duration    // 写入请求超时时间。
	poolWaitTimeout time.Duration    // 等待空闲连接超时时间。
}

// connection把TCP连接和对应的带缓冲读取器绑定在一起。
// 读取器必须跟随连接复用，否则可能丢失已经预读到用户态的数据。
type connection struct {
	net.Conn
	reader *bufio.Reader
}

// reply表示已经完整解析的一条RESP响应。
type reply struct {
	kind  byte   // 响应类型，例如简单字符串或批量字符串。
	value string // 去掉RESP头部和结尾后的实际内容。
}

// serverError表示服务端明确返回的错误响应。
// 这种错误已经完整消费了一帧响应，因此连接仍可以继续复用。
type serverError string

func (e serverError) Error() string {
	return "kvstore: " + string(e)
}

// NewPool检查配置、填充默认值并创建连接池管理结构。
// 此时不会立即连接KVStore，第一条命令到来时才按需建立连接。
func NewPool(config Config) (*Pool, error) {
	// 地址和端口错误属于配置错误，应当在服务启动阶段立即报告。
	if strings.TrimSpace(config.Host) == "" {
		return nil, errors.New("host is empty")
	}
	if config.Port <= 0 || config.Port > 65535 {
		return nil, fmt.Errorf("invalid port %d", config.Port)
	}
	// 没有显式配置的数值统一使用保守默认值。
	if config.PoolSize <= 0 {
		config.PoolSize = defaultPoolSize
	}
	if config.DialTimeout <= 0 {
		config.DialTimeout = defaultDialTimeout
	}
	if config.ReadTimeout <= 0 {
		config.ReadTimeout = defaultReadTimeout
	}
	if config.WriteTimeout <= 0 {
		config.WriteTimeout = defaultWriteTimeout
	}
	if config.PoolWaitTimeout <= 0 {
		config.PoolWaitTimeout = defaultPoolWait
	}

	return &Pool{
		addr:            net.JoinHostPort(config.Host, strconv.Itoa(config.Port)),
		idle:            make(chan *connection, config.PoolSize),
		openSlots:       make(chan struct{}, config.PoolSize),
		dialTimeout:     config.DialTimeout,
		readTimeout:     config.ReadTimeout,
		writeTimeout:    config.WriteTimeout,
		poolWaitTimeout: config.PoolWaitTimeout,
	}, nil
}

// Get向KVStore发送GET命令并返回对应的字符串值。
func (p *Pool) Get(ctx context.Context, key string) (string, error) {
	// 在发包之前检查长度，避免发送服务端必然拒绝的请求。
	if err := validateKey(key); err != nil {
		return "", err
	}

	response, err := p.execute(ctx, "GET", key)
	if err != nil {
		return "", err
	}
	if response.kind != '$' {
		return "", fmt.Errorf("kvstore: GET returned unexpected RESP type %q", response.kind)
	}
	return response.value, nil
}

// VectorSearch向从库发送VSEARCH，只返回相似度最高的一条历史问题。
// 服务端bulk payload格式为“score<TAB>question”，阈值仍由AI-chat判断。
func (p *Pool) VectorSearch(
	ctx context.Context,
	vector []byte,
) (question string, score float32, found bool, err error) {
	if len(vector) == 0 || len(vector) > maxValueBytes {
		return "", 0, false, fmt.Errorf(
			"kvstore: invalid query vector bytes %d", len(vector),
		)
	}
	response, err := p.execute(ctx, "VSEARCH", string(vector))
	if errors.Is(err, ErrNil) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	if response.kind != '$' {
		return "", 0, false, fmt.Errorf(
			"kvstore: VSEARCH returned unexpected RESP type %q",
			response.kind,
		)
	}
	separator := strings.IndexByte(response.value, '\t')
	if separator <= 0 || separator == len(response.value)-1 {
		return "", 0, false, errors.New(
			"kvstore: malformed VSEARCH response",
		)
	}
	parsedScore, err := strconv.ParseFloat(response.value[:separator], 32)
	if err != nil {
		return "", 0, false, fmt.Errorf(
			"kvstore: invalid VSEARCH score: %w", err,
		)
	}
	return response.value[separator+1:], float32(parsedScore), true, nil
}

// Set向KVStore发送SET命令，并确认服务端返回成功响应。
func (p *Pool) Set(ctx context.Context, key, value string) error {
	return p.setValue(ctx, key, value)
}

// SetBytes向KVStore写入原始字节。
// Go字符串本身可以保存\x00等任意字节，因此这里不做Base64转换，
// RESP编码仍然使用实际字节长度。
func (p *Pool) SetBytes(ctx context.Context, key string, value []byte) error {
	return p.setValue(ctx, key, string(value))
}

func (p *Pool) setValue(ctx context.Context, key, value string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	if len(value) > maxValueBytes {
		return fmt.Errorf("kvstore: value is %d bytes, limit is %d", len(value), maxValueBytes)
	}

	response, err := p.execute(ctx, "SET", key, value)
	if err != nil {
		return err
	}
	if response.kind != '+' || response.value != "OK" {
		return fmt.Errorf("kvstore: SET returned unexpected response %q", response.value)
	}
	return nil
}

// Delete删除指定键。键本来就不存在时也视为成功，便于失败回滚重复执行。
func (p *Pool) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}

	response, err := p.execute(ctx, "DEL", key)
	if errors.Is(err, ErrNil) {
		return nil
	}
	if err != nil {
		return err
	}
	if response.kind != '+' || response.value != "OK" {
		return fmt.Errorf("kvstore: DEL returned unexpected response %q", response.value)
	}
	return nil
}

// validateKey检查键是否为空以及是否超过KVStore的协议上限。
func validateKey(key string) error {
	if key == "" {
		return errors.New("kvstore: key is empty")
	}
	if len(key) > maxKeyBytes {
		return fmt.Errorf("kvstore: key is %d bytes, limit is %d", len(key), maxKeyBytes)
	}
	return nil
}

// execute负责一次完整的命令往返：借连接、发送、读取响应、归还连接。
// 只有在确认响应帧完整后才复用连接；网络或协议错误会直接丢弃该连接。
func (p *Pool) execute(ctx context.Context, args ...string) (response reply, err error) {
	// 每条命令独占借用一条连接，避免多个协程的请求和响应交叉。
	conn, err := p.acquire(ctx)
	if err != nil {
		return reply{}, err
	}
	reusable := false
	defer func() {
		// 无论函数从哪个错误分支返回，都必须归还或关闭连接。
		p.release(conn, reusable)
	}()

	// 写超时只约束本次命令发送，不影响连接之后被其他请求复用。
	if err = conn.SetWriteDeadline(deadline(ctx, p.writeTimeout)); err != nil {
		return reply{}, err
	}
	if err = writeAll(conn, encodeCommand(args...)); err != nil {
		return reply{}, err
	}
	// 命令发送完整后再设置读超时，等待KVStore返回一条完整RESP响应。
	if err = conn.SetReadDeadline(deadline(ctx, p.readTimeout)); err != nil {
		return reply{}, err
	}

	response, err = readReply(conn.reader)
	if err != nil {
		var remoteError serverError
		// 键不存在和服务端错误都已完整读取响应，可以安全复用连接。
		// 读取超时、断连或格式错误可能使协议边界不完整，必须关闭连接。
		if errors.Is(err, ErrNil) || errors.As(err, &remoteError) {
			reusable = true
		}
		return reply{}, err
	}
	reusable = true
	return response, nil
}

// acquire优先复用空闲连接；没有空闲连接时，在上限内按需新建。
// 当连接数已经达到上限时，调用方只等待配置允许的时长。
func (p *Pool) acquire(parent context.Context) (*connection, error) {
	// 第一次非阻塞读取可以在常见路径中快速取得空闲连接。
	select {
	case conn := <-p.idle:
		return conn, nil
	default:
	}

	ctx, cancel := context.WithTimeout(parent, p.poolWaitTimeout)
	defer cancel()

	select {
	case conn := <-p.idle:
		return conn, nil
	case p.openSlots <- struct{}{}:
		// 成功写入openSlots表示当前调用取得了一个新连接名额。
		dialer := net.Dialer{Timeout: p.dialTimeout}
		rawConn, err := dialer.DialContext(ctx, "tcp", p.addr)
		if err != nil {
			// 建连失败后归还名额，否则连接池会永久少一个可用位置。
			<-p.openSlots
			return nil, fmt.Errorf("kvstore: connect %s: %w", p.addr, err)
		}
		return &connection{Conn: rawConn, reader: bufio.NewReader(rawConn)}, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("kvstore: wait for connection: %w", ctx.Err())
	}
}

// release根据本次通信结果决定归还连接还是关闭连接。
func (p *Pool) release(conn *connection, reusable bool) {
	if !reusable {
		// 损坏连接不进入空闲队列，并同步释放一个连接名额。
		_ = conn.Close()
		<-p.openSlots
		return
	}
	// 清除本次命令设置的截止时间，再交给下一条命令使用。
	_ = conn.SetDeadline(time.Time{})
	p.idle <- conn
}

// deadline取“操作超时”和“上层上下文截止时间”中更早的一个。
func deadline(ctx context.Context, timeout time.Duration) time.Time {
	value := time.Now().Add(timeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(value) {
		return contextDeadline
	}
	return value
}

// encodeCommand把命令及参数编码成RESP数组。
// 长度使用字节数而不是字符数，因此可以正确发送中文JSON。
func encodeCommand(args ...string) []byte {
	buffer := make([]byte, 0, 64)
	buffer = append(buffer, '*')
	buffer = strconv.AppendInt(buffer, int64(len(args)), 10)
	buffer = append(buffer, '\r', '\n')
	for _, arg := range args {
		buffer = append(buffer, '$')
		buffer = strconv.AppendInt(buffer, int64(len(arg)), 10)
		buffer = append(buffer, '\r', '\n')
		buffer = append(buffer, arg...)
		buffer = append(buffer, '\r', '\n')
	}
	return buffer
}

// writeAll处理短写，直到整条RESP命令都进入套接字或发生错误。
func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := writer.Write(data)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrUnexpectedEOF
		}
		data = data[written:]
	}
	return nil
}

// readReply从连接中读取并解析一条完整RESP响应。
// 当前适配只需要处理简单字符串、错误响应和批量字符串。
func readReply(reader *bufio.Reader) (reply, error) {
	// 第一行包含响应类型以及批量字符串长度或简单字符串内容。
	header, err := reader.ReadString('\n')
	if err != nil {
		return reply{}, err
	}
	if len(header) < 3 || !strings.HasSuffix(header, "\r\n") {
		return reply{}, errors.New("kvstore: malformed RESP header")
	}

	kind := header[0]
	payload := header[1 : len(header)-2]
	switch kind {
	case '+':
		// SET成功时KVStore返回简单字符串+OK。
		return reply{kind: kind, value: payload}, nil
	case '-':
		// 服务端错误已经完整读取，可以由上层决定是否降级。
		return reply{}, serverError(payload)
	case '$':
		// GET使用批量字符串返回值，-1表示键不存在。
		length, err := strconv.Atoi(payload)
		if err != nil || length < -1 {
			return reply{}, errors.New("kvstore: invalid bulk reply length")
		}
		if length == -1 {
			return reply{}, ErrNil
		}
		// 额外读取两个字节，用来校验批量字符串结尾的回车换行。
		data := make([]byte, length+2)
		if _, err = io.ReadFull(reader, data); err != nil {
			return reply{}, err
		}
		if data[length] != '\r' || data[length+1] != '\n' {
			return reply{}, errors.New("kvstore: malformed bulk reply")
		}
		return reply{kind: kind, value: string(data[:length])}, nil
	default:
		return reply{}, fmt.Errorf("kvstore: unsupported RESP reply type %q", kind)
	}
}
