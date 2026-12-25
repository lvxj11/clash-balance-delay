# 对官方文件的修改（共 2 处，均在 `adapter/outboundgroup/loadbalance.go`）

基线：`MetaCubeX/mihomo` `v1.19.36`（commit `d3dadabf36a8bc9b957f3b023e2b41d47cc17cd0`）。
**不要按行号硬套**——上游更新后行号会变；用上下文锚点定位。另外把 `patch/loadbalance_delay.go` 和 `patch/loadbalance_delay_test.go` 复制为 `adapter/outboundgroup/` 下的同名文件。

## 修改 1：`LoadBalanceOption` 增加 4 个字段

锚点：`type LoadBalanceOption struct { ... }`，在现有的 `Strategy` / `HashKey` 两个字段之后追加：

```go
	// 延迟筛选（均只影响 load-balance 组，默认全关且行为与官方一致）：
	// max-delay: 最近一次 url 健康检查延迟上限（毫秒），0 为关闭。
	MaxDelay uint16 `group:"max-delay,omitempty"`
	// lowest-delay-count: 只派发给延迟最低的 K 个有记录的存活节点，0 为关闭。
	LowestDelayCount uint16 `group:"lowest-delay-count,omitempty"`
	// lowest-delay-ttl: 最低延迟排名缓存刷新间隔（秒），0 用默认 5。
	LowestDelayTTL uint `group:"lowest-delay-ttl,omitempty"`
	// strict: 无合格节点时 true 返回 empty-fallback，false 退回官方策略选择。
	Strict bool `group:"strict,omitempty"`
```

> 不需要改 `parser.go`：`structure.Decoder` 不报未知键，`ParseProxyGroup` 的 `case "load-balance"` 仍会把配置解码进 `LoadBalanceOption`。若上游已改掉该解码方式，要相应调整。

## 修改 2：`NewLoadBalance` 策略选择后包装饰器

锚点：`func NewLoadBalance(...)` 内，`switch loadBalanceOption.Strategy { ... }` 整个 `switch` 之后、`return &LoadBalance{ ... }` 之前插入：

```go
	strategyFn = withDelayFilter(strategyFn, delayFilterOption{
		url:           option.URL,
		maxDelay:      loadBalanceOption.MaxDelay,
		lowestCount:   loadBalanceOption.LowestDelayCount,
		ttl:           time.Duration(loadBalanceOption.LowestDelayTTL) * time.Second,
		strict:        loadBalanceOption.Strict,
		emptyFallback: emptyFallback,
	})
```

依赖：

- `loadbalance.go` 已导入 `"time"`（基线中已有，若上游移除需补）；
- `emptyFallback` 是 `NewLoadBalance` 现有入参 `C.Proxy`；
- 新增的 `withDelayFilter` / `delayFilterOption` 来自 `patch/loadbalance_delay.go`。

## 应用后预期 diff 形状

- `adapter/outboundgroup/loadbalance.go`：仅上述 2 处新增（无其它改动）
- 新增 `adapter/outboundgroup/loadbalance_delay.go`
- 新增 `adapter/outboundgroup/loadbalance_delay_test.go`

若出现其它官方文件改动或新文件冲突，先停下来核对，不要强改。

## 参考（基线上的合并 diff）

```diff
--- a/adapter/outboundgroup/loadbalance.go
+++ b/adapter/outboundgroup/loadbalance.go
@@
 type LoadBalanceOption struct {
 	Strategy string `group:"strategy,omitempty"`
 	HashKey  string `group:"hash-key,omitempty"`
+	// 延迟筛选（均只影响 load-balance 组，默认全关且行为与官方一致）：
+	// max-delay: 最近一次 url 健康检查延迟上限（毫秒），0 为关闭。
+	MaxDelay uint16 `group:"max-delay,omitempty"`
+	// lowest-delay-count: 只派发给延迟最低的 K 个有记录的存活节点，0 为关闭。
+	LowestDelayCount uint16 `group:"lowest-delay-count,omitempty"`
+	// lowest-delay-ttl: 最低延迟排名缓存刷新间隔（秒），0 用默认 5。
+	LowestDelayTTL uint `group:"lowest-delay-ttl,omitempty"`
+	// strict: 无合格节点时 true 返回 empty-fallback，false 退回官方策略选择。
+	Strict bool `group:"strict,omitempty"`
 }
@@
 	default:
 		return nil, fmt.Errorf("%w: %s", errStrategy, loadBalanceOption.Strategy)
 	}
+	strategyFn = withDelayFilter(strategyFn, delayFilterOption{
+		url:           option.URL,
+		maxDelay:      loadBalanceOption.MaxDelay,
+		lowestCount:   loadBalanceOption.LowestDelayCount,
+		ttl:           time.Duration(loadBalanceOption.LowestDelayTTL) * time.Second,
+		strict:        loadBalanceOption.Strict,
+		emptyFallback: emptyFallback,
+	})
 	return &LoadBalance{
```
