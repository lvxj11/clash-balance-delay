# AGENTS.md — AI 操作手册

**在本仓库执行任务前先完整读完本文件。** 本仓库 `clash-balance-delay` 是**纯说明与补丁配方仓库**，不包含 mihomo 源码，也不是一个长期分叉。任务通常是：按用户要求，下载**当时最新的官方 mihomo 稳定版源码**，确认官方是否已内置等价能力，评估本配方是否仍适用，套用补丁后本地编译出 `mihomo`。

## 0. 定位与约束

- 非官方项目：与 MetaCubeX、Dreamacro 无关联，不得宣称官方或获官方背书；仓库名含 `clash` 仅用于直观说明内核类型。
- 编写时基线：`MetaCubeX/mihomo` `v1.19.36`，commit `d3dadabf36a8bc9b957f3b023e2b41d47cc17cd0`，GPL-3.0。**基线只是参考，每次先拉最新稳定版再判断。**
- 只有用户明确要求时才执行；**不要**配置定时任务或自动工作流去改源码/发布。上游更新与适配需要 AI/人逐项判断，自动改容易搞崩。
- **不把上游源码提交进本仓库**；本仓库只保持说明与配方。补丁后源码与构建在仓库外的临时目录/用户指定目录进行（除非用户另有指示）。
- **本地自用构建保留官方二进制名 `mihomo`**（避免改名后配置/客户端困惑），不要把含 `mihomo` 的名称用于本仓库/对外项目名；若用户要公开分发构建产物，先提醒其 GPL-3.0 义务与下游命名限制（产物名不得含 `mihomo`）。
- 不要修改用户现有配置；除非用户要求，不要自动启动/重启服务。
- 不向本仓库 push 补丁后的上游源码；任务完成后只向用户汇报。

## 1. 配方概要（要给官方源码加什么）

给 `type: load-balance` 的代理组增加 4 个可选配置（全部默认关闭、默认行为与官方一致）：

| 配置键 | Go 字段 / 类型 | 单位 / 默认 | 语义 |
|---|---|---|---|
| `max-delay` | `MaxDelay uint16` | 毫秒；`0`/不填 = 关闭 | 只派发给该组 `url` 健康检查最近一次延迟 ≤ 此值的节点（每次派发实时读） |
| `lowest-delay-count` | `LowestDelayCount uint16` | 个数；`0`/不填 = 关闭 | 只派发给延迟最低的 K 个“存活且有测速记录”的节点 |
| `lowest-delay-ttl` | `LowestDelayTTL uint` | 秒；`0`/不填 = 默认 5 秒 | top-K 排名缓存刷新间隔；仅 `lowest-delay-count > 0` 时有效 |
| `strict` | `Strict bool` | 默认 `false` | 无合格节点时：`false` 退回官方策略选择；`true` 返回组的 `empty-fallback` |

**全部改动只有 1 个官方文件 + 2 个新文件：**

1. `adapter/outboundgroup/loadbalance.go`：`LoadBalanceOption` 加 4 字段；`NewLoadBalance` 策略 switch 后加 `withDelayFilter(...)` 调用（见 `patch/loadbalance.go.hunks.md`，共 2 处）；
2. 新增 `adapter/outboundgroup/loadbalance_delay.go`（`patch/loadbalance_delay.go`）；
3. 新增 `adapter/outboundgroup/loadbalance_delay_test.go`（`patch/loadbalance_delay_test.go`）。

**不该改**：`parser.go`（`structure.Decoder` 不报未知键，`ParseProxyGroup` 的 `case "load-balance"` 会把配置解进 `LoadBalanceOption`）、`go.mod` 的 `module github.com/metacubex/mihomo` 及任何 import 路径、三种策略函数、`GroupBase`、`constant/`、`adapter/provider/healthcheck.go`。

## 2. 完整语义与实现要点（改前必读）

- **为什么用包装器而不改策略/过滤切片**：三个策略依赖切片长度/下标——`strategyRoundRobin` 的 `idx%length`、`strategyConsistentHashing` 的 `jumpHash(key, len(proxies))` 桶数、`strategyStickySessions` 的 `lruCache` 下标与 `length` 校验。`delayFilterProxy` 只覆写 `AliveForTestUrl`，保持切片长度与顺序不变；结果返回前拆包还原为原始 `C.Proxy`（`tunnel` 会遍历 `Unwrap` 链，官方测试也做指针身份比较）。
- **合格判定**（仅对本组 `url` 生效；其它 url 原样委托官方）：
  1. 官方 `AliveForTestUrl` 为真；
  2. `allowed == nil` 或 `allowed[index]` 为真（top-K 成员）；
  3. `maxDelay == 0` 或 `LastDelayForTestUrl(url) <= maxDelay`。
- **top-K 排名**（`newDelayFilterSnapshot`）：只收“有测速记录”的节点——`LastDelayForTestUrl(url) != 0xffff`（`0xffff` 同时表示无记录或不存活，见 `adapter/adapter.go` 的 `LastDelayForTestUrl`）；按 `delay` 升序、同延迟按组内下标升序；取前 `min(K, 有记录数)`；**不足 K 不补位**（未测速节点不参与）。与 `max-delay` 同开：先满足 `delay <= maxDelay`，再在其中取最低 K 个（等价于先过滤再排序）。
- **缓存**：`delayFilterSnapshot` 不可变、`atomic.Pointer` 发布，无锁。重建条件：快照为 nil、top-K 过 TTL、或 `GetProxies` 返回切片身份变了（长度 + 首元素地址；provider 版本不变时 `GetProxies` 返回缓存的同一 `providerProxies`，版本变化才生成新切片）。`max-delay` 不依赖缓存，每次派发实时读；TTL 只影响 top-K 成员快照。并发重建幂等、无害。
- **无合格节点分支**：
  1. 策略返回 `delayFilterProxy` 且 `AliveForTestUrl` 仍为真 → 拆包返回真实节点；
  2. 策略返回未合格节点（它自己的 `proxies[0]` 兜底，如 sticky-sessions 多次哈希失败）→ 先在包装列表里 `firstAllowed` 找仍合格的节点，找到就返回它；
  3. 一个合格节点都没有 → `strict=false` 用**原始 proxies** 再调一次原策略（官方行为）；`strict=true` 返回 `emptyFallback`。
- **组本身为空**：`GetProxies` 返回 `[emptyFallback]` 时直接交给策略，不套筛选（`withDelayFilter` 内按 `proxies[0] == opt.emptyFallback` 判断）。
- **strict 风险提示**：`empty-fallback` 默认 `COMPATIBLE`（`parser.go` → `config/config.go` → `adapter/outbound/direct.go`，实为 Direct 变体），会直连泄漏。`strict: true` 时应提示用户配置 `empty-fallback: REJECT`。
- **测试注意**：`strategyRoundRobin` 只在 `touch=true` 时推进 `idx`；官方 `loadbalance_test.go` 定义了 `testUrl` 与 `request` 辅助函数，参考测试复用它们——若上游改掉/删掉这些辅助名，要相应调整测试文件。
- **性能**：缓存方案 100 节点下每次派发约 0.07~0.22µs、0~1 alloc（官方同量级）；top-K 排序只在快照重建/TTL 到期时做。不要把排序或全量扫描放进每次派发；不要在无合格节点的每连接路径加日志（会刷屏）。

## 3. 标准操作流程

### 第 1 步：获取最新官方稳定版源码

```bash
# 列 tag（选最新正式版，形如 v1.19.36；不要拿 Alpha/Beta 分支当源码基线）
git ls-remote --tags https://github.com/MetaCubeX/mihomo.git

# 拉源码到临时目录（不要放进本仓库）
rm -rf /tmp/mihomo-build && git clone --depth 1 --branch <latest-stable-tag> \
  https://github.com/MetaCubeX/mihomo.git /tmp/mihomo-build
cd /tmp/mihomo-build
git log -1 --format='%H %s'
```

若网络不通/超时，重试或换镜像/用户已有源码目录；不要用旧代码冒充最新。记录使用的 tag 与 commit，最终汇报。

### 第 2 步：先查官方是否已实现等价功能（不可跳过）

```bash
git log --oneline v1.19.36..HEAD -- adapter/outboundgroup/ docs/config.yaml
grep -rnE 'max-delay|lowest-delay|delay-threshold|delay-limit|top-n|top-k|strict' \
  adapter/outboundgroup/loadbalance.go adapter/outboundgroup/parser.go docs/config.yaml | head -50
grep -n 'type LoadBalanceOption' -A 30 adapter/outboundgroup/loadbalance.go
grep -n 'func NewLoadBalance' -A 60 adapter/outboundgroup/loadbalance.go
```

也可以看 README/CHANGELOG/文档里 load-balance 的配置说明，确认是否有：延迟上限、最低延迟 K 个节点、选择失败时的回退策略等等价选项。

- **官方已有等价能力** → 不要套补丁；直接采用官方配置，向用户说明并建议废弃本配方（若用户同意再更新本仓库文档/标注状态）。
- **官方部分实现** → 以官方设计为准，只改配方确认缺少的部分，尽量最小 diff。
- **官方没有** → 继续第 3 步。

### 第 3 步：评估配方适用性

在上游源码中逐项确认（名字/语义变了不要硬套，先适配或停下报告）：

1. `adapter/outboundgroup/loadbalance.go` 仍有 `type strategyFn = func(proxies []C.Proxy, metadata *C.Metadata, touch bool) C.Proxy`（或兼容签名）；
2. 仍有 `LoadBalanceOption`，`NewLoadBalance(option GroupCommonOption, loadBalanceOption LoadBalanceOption, emptyFallback C.Proxy, providers []P.ProxyProvider)`；三个策略 `strategyRoundRobin` / `strategyConsistentHashing` / `strategyStickySessions` 仍通过 `proxy.AliveForTestUrl(url)` 判断节点可用性；
3. `C.Proxy` 仍提供 `AliveForTestUrl(url string) bool` 与 `LastDelayForTestUrl(url string) uint16`；`0xffff` 仍表示无记录/不可用；
4. `ParseProxyGroup` 仍用 `structure` 解码器把 load-balance 配置解进 `LoadBalanceOption`（未知键不报错）；`group` tag 参数名未被占用；
5. `GroupBase.GetProxies` 仍在空列表时返回 `[]C.Proxy{EmptyFallback()}`；`NewLoadBalance` 仍持有 `emptyFallback`；
6. `loadbalance.go` 是否仍导入 `"time"`（第 2 处修改需要 `time.Duration`）；`loadbalance_test.go` 是否仍有 `testUrl` / `request` 辅助函数（参考测试用到）。

**每一项有变化**：按新代码调整命名/调用/测试；若语义变化（例如 `LastDelayForTestUrl` 不再用 `0xffff`、策略判定不再走 `AliveForTestUrl`、模块路径改变）则停下来向用户说明，不要勉强打补丁。

### 第 4 步：套用补丁

```bash
cp <此仓库>/patch/loadbalance_delay.go      /tmp/mihomo-build/adapter/outboundgroup/loadbalance_delay.go
cp <此仓库>/patch/loadbalance_delay_test.go /tmp/mihomo-build/adapter/outboundgroup/loadbalance_delay_test.go
```

然后按 `patch/loadbalance.go.hunks.md` 在 `/tmp/mihomo-build/adapter/outboundgroup/loadbalance.go` 做 2 处修改（用上下文锚点定位，别按固定行号）。**只应改这 1 个官方文件**；如果参考测试文件确认已适配当前上游（例如新旧测试辅助函数名冲突），只在新文件内调整，不动官方测试文件。

### 第 5 步：验证与构建

```bash
cd /tmp/mihomo-build
gofmt -l adapter/outboundgroup/
go test ./adapter/outboundgroup/ -count=1
go test ./adapter/outboundgroup/ -run 'TestDelayFilter|TestLoadBalance' -count=1 -v
go vet ./adapter/outboundgroup/
go build ./...

# 按官方 Makefile/CI 风格构建本地二进制（保留官方名 mihomo；默认 GOAMD64=v3，老 CPU 用 GOAMD64=v1）
VERSION=$(git describe --tags)
BUILDTIME=$(date -u)
CGO_ENABLED=0 GOAMD64=v3 go build -tags with_gvisor -trimpath \
  -ldflags "-X 'github.com/metacubex/mihomo/constant.Version=${VERSION}' \
    -X 'github.com/metacubex/mihomo/constant.BuildTime=${BUILDTIME}' \
    -w -s -buildid=" \
  -o mihomo .
# 注意：-w -s -buildid= 不可省略，否则会保留调试信息/符号表，体积约 90M；官方方式约 64M
# 配置冒烟（-t 为官方配置测试参数）：
./mihomo -t -f <用户的 config.yaml>
```

若用户未指定输出位置，把最终二进制放到合理位置（如 `/tmp/mihomo-build/mihomo` 或与用户约定），汇报路径、版本、测试/构建结果。不要擅自覆盖用户正在用的二进制/服务。

### 第 6 步：汇报格式

至少包含：上游 tag/commit；官方是否已有等价功能及依据；适用性检查结论/做了哪些适配；`git diff --stat`（应只有 1 个官方文件小改 + 2 个新文件）；测试、vet、build、配置冒烟结果；二进制路径；是否建议更新/废弃本仓库配方。

## 4. 失败处理

- 编译/测试失败、冲突无法确定、官方接口语义发生变化 → 停下并说明现象与阻塞点，不要删除/绕过测试、不要 `git reset --hard` 丢弃改动、不要强推。
- 本仓库只做说明与参考；不要把补丁后的源码复制回本仓库或 amend 本仓库历史（除非用户明确要求更新配方）。
- 官方已经实现等价功能时直接切换官方配置，不修改本仓库源码。
