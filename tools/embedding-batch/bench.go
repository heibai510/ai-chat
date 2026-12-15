package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 80, IdleConnTimeout: 90 * time.Second}}
var corpus = []string{
	"如何实现红黑树插入操作请解释节点变色和旋转时需要注意哪些边界条件并给出一个可以运行的例子",
	"如何证明三角形内角之和请分别用平行线和辅助线解释每一步推导中使用的几何定理",
	"如何安排周末出游的路线如果带着老人和孩子出门需要准备什么物品怎样安排交通和午休时间",
	"怎样排查数据库连接超时当大量请求同时写入时如何通过监控定位阻塞并减少请求排队时间",
	"如何计算两个事件的概率如果事件相互独立和存在依赖关系时应该如何选择正确的公式进行计算",
	"怎样制作简单健康的早餐请列举适合上班族的食材并说明如何控制成本以及提前准备食材",
	"怎样优化向量检索的性能请分析向量维度和索引规模对查询速度的影响以及如何衡量召回率",
	"如何求解一元二次方程组请分析不同条件下的解法并说明如何用图像直观理解根的个数",
	"如何提高每天的学习效率请根据日常安排制定计划并说明如何定期复习巩固新学到的知识",
	"怎样实现线程安全的队列请解释如何使用互斥锁和条件变量处理生产者和消费者之间的同步问题",
	"如何证明数列的极限存在请用单调性和有界性进行分析并给出不满足条件时的反例",
	"如何规划家庭每月的开销请按照收入和固定支出给出具体建议并说明如何记录每周消费情况",
	"怎样解决缓存穿透的问题请结合具体例子说明解决过程以及需要注意的事项",
	"如何理解二叉树遍历顺序请结合具体例子说明解决过程以及需要注意的事项",
	"怎样用归纳法证明不等式请结合具体例子说明解决过程以及需要注意的事项",
	"如何计算矩阵的特征向量请结合具体例子说明解决过程以及需要注意的事项",
	"如何减少长途旅行的疲劳请结合具体例子说明解决过程以及需要注意的事项",
	"怎样提高跑步训练的效率请结合具体例子说明解决过程以及需要注意的事项",
	"如何使用协程处理高并发请结合具体例子说明解决过程以及需要注意的事项",
	"如何计算正态分布的方差请结合具体例子说明解决过程以及需要注意的事项",
	"怎样科学安排午休的时间请结合具体例子说明解决过程以及需要注意的事项",
	"如何确定最短路径的长度请结合具体例子说明解决过程以及需要注意的事项",
	"怎样选择合适的排序算法请结合具体例子说明解决过程以及需要注意的事项",
	"如何解决多线程死锁问题请结合具体例子说明解决过程以及需要注意的事项",
	"如何制定合理的阅读计划请结合具体例子说明解决过程以及需要注意的事项",
	"如何规划一周的健康饮食请结合具体例子说明解决过程以及需要注意的事项",
	"怎样证明圆周角相关定理请结合具体例子说明解决过程以及需要注意的事项",
	"怎样优化大文件传输速度请结合具体例子说明解决过程以及需要注意的事项",
	"如何进行家庭植物的养护请结合具体例子说明解决过程以及需要注意的事项",
	"如何计算曲线围成的面积请结合具体例子说明解决过程以及需要注意的事项",
	"怎样设计可靠的消息队列请结合具体例子说明解决过程以及需要注意的事项",
	"如何提高中文写作的能力请结合具体例子说明解决过程以及需要注意的事项"}

func query(i, n int) string {
	s := corpus[i%len(corpus)]
	for j := 1; len([]rune(s)) < n; j++ {
		s += "。接下来请说明" + corpus[(i+j*5)%len(corpus)]
	}
	return string([]rune(s)[:n])
}

type Result struct {
	ID     string
	MS     float64
	Error  string
	Server float64
}

func send(id string, s []string) (e string, m float64) {
	b, _ := json.Marshal(map[string][]string{"texts": s})
	req, _ := http.NewRequest("POST", "http://127.0.0.1:8000/embed", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.Header.Set("X-Embed-Bench", id)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err.Error(), 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, resp.Body)
		return resp.Status, 0
	}
	var v struct {
		Count, Dimension int
		Vectors          [][]float32
		Elapsed          float64 `json:"elapsed_ms"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return err.Error(), 0
	}
	if v.Count != len(s) || v.Dimension != 512 || len(v.Vectors) != len(s) {
		return "shape", 0
	}
	for _, vec := range v.Vectors {
		if len(vec) != 512 {
			return "dim", 0
		}
		sum := 0.
		for _, x := range vec {
			sum += float64(x * x)
		}
		if math.Abs(sum-1) > 0.001 {
			return "norm", 0
		}
	}
	return "", v.Elapsed
}
func cpu() float64 {
	b, err := os.ReadFile(os.Getenv("CG") + "/cpu.stat")
	if err != nil {
		panic(err)
	}
	x, _ := strconv.ParseFloat(strings.Fields(string(b))[1], 64)
	return x / 1e6
}
func mem() int64 {
	b, _ := os.ReadFile(os.Getenv("CG") + "/memory.current")
	v, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return v
}
func num(i int) int {
	v, e := strconv.Atoi(os.Args[i])
	if e != nil {
		panic(e)
	}
	return v
}
func main() {
	tag := os.Args[1]
	c, n, count, sec := num(2), num(3), num(4), num(5)
	inputs := make([]string, len(corpus))
	for i := range inputs {
		inputs[i] = query(i, n)
	}
	batch := num(6)
	if batch < 1 || batch > len(inputs) || c != 1 {
		panic("batch or concurrency")
	}
	get := func(i int) []string {
		out := make([]string, batch)
		for j := range out {
			out[j] = inputs[(i*batch+j)%len(inputs)]
		}
		return out
	}
	for i := 0; i < 3; i++ {
		if e, _ := send("", get(i)); e != "" {
			panic(e)
		}
	}
	var seq int64
	var wg sync.WaitGroup
	rows := make([][]Result, c)
	peak := mem()
	stop := make(chan bool)
	done := make(chan bool)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- true
				return
			case <-ticker.C:
				if v := mem(); v > peak {
					peak = v
				}
			}
		}
	}()
	before := cpu()
	start := time.Now()
	deadline := start.Add(time.Duration(sec) * time.Second)
	for w := 0; w < c; w++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			for {
				idx := int(atomic.AddInt64(&seq, 1) - 1)
				if count > 0 && idx >= count || sec > 0 && time.Now().After(deadline) {
					break
				}
				id := fmt.Sprintf("%s-%d", tag, idx)
				t := time.Now()
				err, m := send(id, get(idx))
				elapsed := time.Since(t).Seconds() * 1000
				rows[k] = append(rows[k], Result{id, elapsed, err, m})
			}
		}(w)
	}
	wg.Wait()
	seconds := time.Since(start).Seconds()
	util := (cpu() - before) / seconds * 100
	close(stop)
	<-done
	ok, total := 0, 0
	for _, r := range rows {
		for _, x := range r {
			total++
			if x.Error == "" {
				ok++
			}
		}
	}
	f, err := os.Create(tag + ".json")
	if err != nil {
		panic(err)
	}
	if err = json.NewEncoder(f).Encode(map[string]interface{}{"batch": batch, "vps": float64(ok*batch) / seconds, "tag": tag, "start": start, "seconds": seconds, "cpu": util, "memory": peak, "inputs": inputs, "rows": rows, "ok": ok, "total": total, "qps": float64(ok) / seconds}); err != nil {
		panic(err)
	}
	f.Close()
	fmt.Printf("%s %d/%d %.2f vec/s %.1f%% CPU %.0f MiB %.3fs\n", tag, ok, total, float64(ok*batch)/seconds, util, float64(peak)/1048576, seconds)
	if ok*10 < total*9 {
		os.Exit(2)
	}
}
