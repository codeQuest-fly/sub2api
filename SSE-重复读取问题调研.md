---
调研主题: sub2api 请求 Claude(code)时上游 SSE "同一个消息被重复读取" 问题
调研时间: 2026-07-04
分析对象源码: /Users/mac/work/ai/agents/sub2api/backend (真实源码; ent + internal/service 结构)
分支: codex/fix-sub2api-injection
状态: 结论基于亲手 Read 的真实 file:line; 已标注"确证 / 推断 / 待确认"
---

# 结论速览(TL;DR)

被抓包看到的"同一个消息被反复发往上游 Anthropic"，**不是单一原因**，而是三条"用同一个请求体(body)重打上游"的路径之一或叠加：

| 机制 | 谁在重发 | 特征(如何在日志里辨认) | 是否用同一 body |
|---|---|---|---|
| ①HTTP 层重试 | sub2api 内部(同一账号) | `attempt` 从 1 递增到最多 5；account 不变 | 是(`:2395` 每次重建请求) |
| ②账号 failover | sub2api 内部(换账号) | `attempt` 重置为 1，但 **account 变化**；有 `switching account N/M` 日志 | 是(handler `continue` 用同一 parsedReq) |
| ③客户端重发 | 客户端(Claude Code) | 每条都是 `attempt 1`、account 可能固定、伴随 `forwardErr=broken pipe` | 是(客户端自己重发同一 messages) |

**针对用户提供的这条日志**：

```
attempt 1  status=200  streamErr=<nil>  forwardErr=broken pipe
dataChunks=1093 totalBytes=134657 firstByte=1.911s duration=6.301s account=99992(ID:207)
```

判定为 **③客户端重发**（不是 sub2api 内部重试）。依据：`attempt` 恒为 1 排除机制①；`forwardErr=broken pipe`（下游先断）而非 `event: error`，排除机制②。**根因是：客户端(或中间代理)在拿到完整响应前就断开了连接，然后用同一个请求重发，如此往复。**

⚠️ 但机制①②是真实存在于代码里的"同一消息重打上游"放大器，若用户在其它日志里看到 account 变化或 attempt 递增，则是它们在起作用。下面逐一给出代码证据。

---

# 一、日志逐字段解读

| 字段 | 值 | 含义 |
|---|---|---|
| `attempt 1` | 1 | 第 1 次尝试，**没有触发 sub2api 内部 HTTP 重试**(否则会到 2/3/…5) |
| `status=200` | 200 | 上游 Anthropic 正常返回，**不满足任何重试/failover 条件** |
| `streamErr=<nil>` | nil | sub2api 从上游 `bufio.Scanner` **完整读完了整条 SSE**，读上游侧无错误 |
| `forwardErr=broken pipe` | broken pipe | **向下游客户端写数据时失败** —— 客户端已把连接关掉 |
| `firstByte=1.911s` | 1.9s | 首字节偏慢 |
| `duration=6.301s` | 6.3s | 整条流耗时 6.3s |
| `account=99992(ID:207)` | 固定 | 本条固定为同一账号(结合 sticky session) |

`broken pipe` 是标准的"对端已关闭连接、本端还在写"错误。这里"对端"是客户端(Claude Code)，"本端"是 sub2api。**所以是客户端先断开。**

---

# 二、三条"重复读取同一消息"的代码级证据

真实转发链路：`handler/gateway_handler.go` 的账号循环 → `service/gateway_service.go: Forward()` 的 attempt 循环 → `handleStreamingResponse()` 流式转发。

## 机制① HTTP 层重试（同账号，attempt 1→5）

`gateway_service.go:2393` 起的重试循环，**每次重试都用同一个 `body` 重新构建上游请求**：

```go
// gateway_service.go:2390-2404
// 重试循环
retryStart := time.Now()
for attempt := 1; attempt <= maxRetryAttempts; attempt++ {
    // 构建上游请求（每次重试需要重新构建，因为请求体需要重新读取）
    upstreamReq, err := s.buildUpstreamRequest(ctx, c, account, body, token, tokenType, reqModel)
    ...
    resp, err = s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, ...)
```

触发条件（`:2563`）：仅当 `resp.StatusCode >= 400 && != 400 && shouldRetryUpstreamError` 才 `continue` 重试。

常量（`:1949-1961`）：
```go
maxRetryAttempts = 5            // 最多 5 次（含首次）
retryBaseDelay   = 300ms        // 指数退避
retryMaxDelay    = 3s
maxRetryElapsed  = 10s          // 总重试预算
```

`shouldRetryUpstreamError`（`:1963`）：OAuth 账号仅 403 重试；APIKey 账号按未配置错误码重试。

**特征：这种重复会让 `attempt` 递增（1→2→…），account 不变。** 用户日志 attempt=1，说明**不是它**。

## 机制② 账号 failover（换账号重打，同一 body）

有两个入口都会返回 `UpstreamFailoverError`，导致 handler 换账号：

### 入口 2a：上游 HTTP 4xx/5xx

`shouldFailoverUpstreamError`（`:1974-1981`）——**这些状态码会换账号**：
```go
switch statusCode {
case 401, 403, 429, 529:
    return true
default:
    return statusCode >= 500
}
```
命中后 `Forward` 返回 `&UpstreamFailoverError{StatusCode: ...}`（`:2653 / :2685`）。

### 入口 2b：SSE 流内出现 `event: error`（⚠️ 重点）

即使 HTTP 是 200，只要上游 SSE 流里有一行等于 `event: error`，也会触发换账号：

```go
// gateway_service.go:3280-3287
line := ev.line
if line == "event: error" {
    // 上游返回错误事件，如果客户端已断开仍返回已收集的 usage
    if clientDisconnected {
        return &streamingResult{usage: usage, ..., clientDisconnect: true}, nil
    }
    return nil, errors.New("have error in stream")
}
```
```go
// gateway_service.go:2745-2752  Forward 里
streamResult, err := s.handleStreamingResponse(...)
if err != nil {
    if err.Error() == "have error in stream" {
        return nil, &UpstreamFailoverError{StatusCode: 403}   // ← 转成 failover
    }
    return nil, err
}
```

### handler 侧：换账号用同一 body 重打

```go
// gateway_handler.go:426-441
if err != nil {
    var failoverErr *service.UpstreamFailoverError
    if errors.As(err, &failoverErr) {
        failedAccountIDs[account.ID] = struct{}{}
        lastFailoverStatus = failoverErr.StatusCode
        if switchCount >= maxAccountSwitches { ... return }
        switchCount++
        log.Printf("Account %d: upstream error %d, switching account %d/%d", ...)
        continue    // ← 回到 for 循环顶部(:337)，用同一个 parsedReq/body 选新账号重打
    }
    ...
}
```

外层 `for {}`（`:337`）每次 `continue` 都用**同一个 `parsedReq`**（请求体不变）调用 `SelectAccountWithLoadAwareness` 选一个未失败过的新账号，再 `Forward`。

**特征：这种重复会让 account 变化、`attempt` 每换一个账号又从 1 开始、并伴随 `switching account N/M`(`:436`) 或 `[Forward] Upstream error (failover)`(`:2665`) 日志。**

> 这是 sub2api **主动**"把同一消息重复打上游"的最隐蔽入口：Anthropic 过载时会以 `event: error`（`overloaded_error`）在 200 流中返回，sub2api 逐个账号重打同一请求，直到 `maxAccountSwitches` 用尽。若某请求内容被多个账号一致拒绝，就会出现"同一消息连打多个账号"。

## 机制③ 客户端断开(broken pipe)后重发 —— 本条日志的实际情况

写下游失败即判定客户端断开，之后 **sub2api 不重试**，但会继续 drain 上游：

```go
// gateway_service.go:3315-3323
// 写入客户端（统一处理 data 行和非 data 行）
if !clientDisconnected {
    if _, err := fmt.Fprintf(w, "%s\n", line); err != nil {
        clientDisconnected = true
        log.Printf("Client disconnected during streaming, continuing to drain upstream for billing")
    } else {
        flusher.Flush()
    }
}
```

`clientDisconnected=true` 后，循环**不 break**，继续把上游 SSE 读完（为了计费 usage），直到上游 EOF（`:3251-3258`）或超时（`:3339-3342`）才返回：

```go
// gateway_service.go:3229
clientDisconnected := false // 客户端断开标志，断开后继续读取上游以获取完整usage
```

sub2api 对 broken pipe **既不重试也不换号**（handler `:426` 处 err==nil，直接走到异步记账后 return）。**所以"重复"来自客户端自己重发。**

---

# 三、根因链（为什么客户端会反复断开重发）——本问题的核心

对本条日志，事实链是：

```
上游首字节 1.9s / 整条 6.3s（偏慢）
        │
        ▼
客户端(Claude Code) 或 中间反代(nginx等) 在收到完整响应/结束信号前，达到 read/idle 超时 → 主动断开
        │
        ▼
sub2api 侧写下游失败 → forwardErr=broken pipe，但仍继续 drain 上游 ~6s（占着 account 99992 的并发槽）
        │
        ▼
客户端用【同一个 messages 请求】重发 → sub2api 全新 attempt 1，(sticky session 下)仍路由到 account 99992
        │
        ▼
旧的"僵尸连接"还占着并发槽 → 新请求可能排队/更慢 → 更容易再次超时断开 → 恶性循环
        │
        ▼
抓包表现：同一个消息被一遍遍发往上游
```

**放大器（代码确证）**：客户端断开后 sub2api 仍读完整条上游流（`:3316` 之后循环不 break，到 `:3258` 才结束），一个被放弃的请求会在后台空跑数秒、持续占用该账号并发槽（并发槽在 `Forward` 返回后才由 `accountReleaseFunc()`(`gateway_handler.go:423-425`) 释放）。高频重发时僵尸连接叠加，进一步推高延迟。

**为什么客户端会在 6.3s 内超时？（推断，需外部确认）**
- 客户端 Claude Code / Anthropic SDK 的 stream 超时或 idle 超时较短；
- 或中间 nginx 未对 SSE 关闭缓冲（服务端已发 `X-Accel-Buffering: no`，`:3148`，但需确认代理侧真的生效、且 `proxy_read_timeout` 足够大）；
- 首字节 1.9s 已占掉不少预算，慢账号(account 99992)是诱因。

---

# 四、如何快速区分是哪种机制（排查指引）

按顺序看**连续多条**日志：

1. **看 `account=` 是否变化**
   - 固定不变 → 机制③(客户端重发) 或 机制①(同账号HTTP重试)
   - 变化 → 机制②(failover 换账号)；同时应能看到 `switching account N/M`（`gateway_handler.go:436`）或 `[Forward] Upstream error (failover)`（`gateway_service.go:2665`）
2. **看 `attempt` 是否递增**
   - 递增(2/3/…) → 机制①(HTTP 4xx/5xx 重试)，同时会有 `upstream error <code>, retry N/5`（`gateway_service.go:2598`）
   - 恒为 1 → 机制②或③
3. **看有没有 `forwardErr=broken pipe` / `Client disconnected during streaming`（`:3319`）**
   - 有 → 机制③(客户端先断)
4. **看有没有 `have error in stream` / `event: error` 相关**
   - 有 → 机制②入口2b(上游流内错误触发换号)
5. **看客户端与 nginx 超时配置**（机制③根因）

---

# 五、修复 / 规避建议

### 针对本问题（机制③，优先级最高）
1. **排查链路超时**：确认 Claude Code 客户端与中间 nginx/网关的 read/idle 超时；nginx 需 `proxy_read_timeout 300s;`、`proxy_buffering off;`，确认服务端的 `X-Accel-Buffering: no`(`:3148`) 在代理侧生效。
2. **给慢账号降权**：account 99992 首字节 1.9s 明显偏慢，降低其调度优先级/权重，减少触发客户端超时。
3. **客户端断开后尽早停止 drain**：当前断开后仍读完整条上游（`:3316` 之后不 break），建议在检测到客户端断开时 `cancel` 上游 ctx 或提前 break（牺牲精确 usage，换取及时释放并发槽），避免僵尸连接堆积放大延迟。
4. **观测**：`ClientDisconnect=true` 的请求目前 `err==nil` 当成功返回（`ForwardResult.ClientDisconnect`，`:2771`），容易被误判为成功，掩盖"大面积超时重发"。建议单独埋点/告警。

### 针对内部放大机制（机制②，防止同一消息被 sub2api 打爆上游）
5. **限制 `event: error` 触发的 failover 面**：机制②入口2b 把任何 `event: error` 一律当 403 换账号（`:2747-2750`），对"内容类/请求本身导致的错误"会无意义地在多个账号间重打同一消息。建议区分"账号级错误(过载/限流)"与"请求级错误(内容被拒)"，后者不应 failover。
6. **确认 `maxAccountSwitches` 值**（handler 字段 `h.maxAccountSwitches`，`gateway_handler.go:332`）并结合业务设合理上限，避免一个请求横扫账号池。

---

# 六、待确认 / 重要前提

1. **线上二进制版本与源码不一致（重要）**：用户日志里的精确文案
   `Anthropic upstream SSE (attempt N) ... dataChunks=... firstByte=... streamErr=... forwardErr=...`
   在当前 checkout(`/Users/mac/work/ai/agents/sub2api/backend`) **搜不到**（当前版本流式函数是逐行透传，未打印这条汇总日志）。说明**线上跑的是另一个 commit/tag 的二进制**，只是转发/重试语义与本文分析一致。要 100% 对齐，请拉取线上二进制对应的 git commit 复核。
2. **另一处坑**：当前工作目录 `/Users/mac/work/ai/agents/sub2api-new/sub2api/backend` 里的 Go 文件是 **0 字节空壳**，真实源码在 `/Users/mac/work/ai/agents/sub2api/backend`。本文所有行号基于后者。
3. **客户端/代理超时配置**：机制③的根因（客户端为何 6.3s 内断开）无法从服务端源码证实，需确认 Claude Code 及中间反代的实际超时与缓冲设置。
4. **`maxAccountSwitches` 默认值**：未在本次 Read 范围内取到具体数值，需读 `gateway_handler.go` 中 `h.maxAccountSwitches` 的初始化。

---

# 附：关键代码位置索引（真实 file:line）

| 位置 | 说明 |
|---|---|
| `internal/handler/gateway_handler.go:337` | 账号选择/failover 外层 for 循环 |
| `internal/handler/gateway_handler.go:421` | 调 `gatewayService.Forward(ctx, c, account, parsedReq)` |
| `internal/handler/gateway_handler.go:426-437` | failover 判定 + `switchCount++; continue`（换账号重打同一 body） |
| `internal/handler/gateway_handler.go:423-425` | `accountReleaseFunc()` 释放账号并发槽 |
| `internal/service/gateway_service.go:1949-1961` | 重试常量 `maxRetryAttempts=5` 等 |
| `internal/service/gateway_service.go:1974-1981` | `shouldFailoverUpstreamError`：401/403/429/529/≥500 |
| `internal/service/gateway_service.go:2393` | attempt 重试循环（同账号，1→5） |
| `internal/service/gateway_service.go:2395` | `buildUpstreamRequest`：每次用同一 body 重建请求 |
| `internal/service/gateway_service.go:2563` | HTTP 层重试触发条件 |
| `internal/service/gateway_service.go:2653/2685` | 返回 `UpstreamFailoverError`（HTTP 错误 failover） |
| `internal/service/gateway_service.go:2745-2752` | `have error in stream` → `UpstreamFailoverError{403}` |
| `internal/service/gateway_service.go:3136` | `handleStreamingResponse` 流式转发函数入口 |
| `internal/service/gateway_service.go:3229` | `clientDisconnected` 标志：断开后仍 drain 上游 |
| `internal/service/gateway_service.go:3280-3287` | SSE 流内 `event: error` → `have error in stream` |
| `internal/service/gateway_service.go:3316-3323` | 写下游失败 → broken pipe → 置断开标志（不重试） |
| `internal/service/gateway_service.go:3148` | `X-Accel-Buffering: no` |
