# Captchala Go SDK

[English](https://github.com/Captcha-La/captchala-go/blob/main/README.md) · **简体中文** · [日本語](https://github.com/Captcha-La/captchala-go/blob/main/README.ja.md) · [한국어](https://github.com/Captcha-La/captchala-go/blob/main/README.ko.md) · [Español](https://github.com/Captcha-La/captchala-go/blob/main/README.es.md) · [Português (BR)](https://github.com/Captcha-La/captchala-go/blob/main/README.pt-BR.md) · [Deutsch](https://github.com/Captcha-La/captchala-go/blob/main/README.de.md)

服务端验证 Captcha Token 的 Go SDK。

- [官网](https://captcha.la)
- [文档](https://docs.captcha.la/zh-CN/sdk/server-go)
- [Dashboard](https://dash.captcha.la)

## 安装

```bash
go get github.com/Captcha-La/captchala-go
```

## 快速开始

```go
package main

import (
    "fmt"
    "log"

    captchala "github.com/Captcha-La/captchala-go"
)

func main() {
    // 创建客户端
    client := captchala.NewClient("your_app_key", "your_app_secret")

    // 验证 Token
    result, err := client.Validate(token)
    if err != nil {
        log.Printf("验证错误: %v", err)
    }

    if result.Valid {
        fmt.Println("验证通过")
        if result.Offline {
            fmt.Println("这是离线验证")
        }
    } else {
        fmt.Printf("验证失败: %s\n", result.Error)
    }
}
```

## API

### `NewClient(appKey, appSecret string) *Client`

创建客户端实例（默认 5 秒超时）。

### `NewClientWithTimeout(appKey, appSecret string, timeout time.Duration) *Client`

创建客户端实例（自定义超时时间）。

### `Client.Validate(token string) (*ValidateResult, error)`

验证 Token（消费 Token）。

### `Client.ValidateWithOptions(token string, keepToken bool) (*ValidateResult, error)`

验证 Token。如果 `keepToken` 为 `true`，Token 不会被消费，可以重复验证。

### `Client.ValidateWithClientIP(token string, keepToken bool, clientIP string) (*ValidateResult, error)`

校验 Token 并透传终端用户 IP。IP **可选但建议传** —— 传你入站请求里取到的终端
用户 IP, 用于额外的风控校验; 不传也可以(则用 `Validate` / `ValidateWithOptions`)。

```go
result, err := client.ValidateWithClientIP(token, false, userIP)
```

### `ValidateResult` 结构

```go
type ValidateResult struct {
    Valid       bool        // 验证是否通过
    Offline     bool        // 是否为离线验证
    ClientOnly  bool        // 是否为纯客户端 Token
    ChallengeID string      // 挑战 ID
    Action      string      // 业务动作
    UID         string      // server_token 签发时绑定的 user ID, 用于核对身份
    Error       string      // 错误信息
    Warning     string      // 警告信息
    CaptchaArgs CaptchaArgs // 解题上下文回显(仅供参考)
}

// CaptchaArgs 为解题当时记录的上下文, validate 时回显(仅供参考, 不参与判定)。
type CaptchaArgs struct {
    Platform  string // web / android / ios / flutter / windows / ...
    UserIP    string // 解题时记录的用户 IP
    Referer   string // web: 解题页面 URL(native 为空)
    Pkg       string // native: app 包名 / bundle id(web 为空)
    SolvedAt  int64  // 解题完成时间(unix 秒)
    RiskScore int64  // 0-100, 越高越可疑
}
```

### 校验 `bind_uid`

如果签发 `server_token` 时带了 `bind_uid = "user_42"`, 校验时核对：

```go
result, err := client.Validate(token)
if err == nil && result.Valid && result.UID != expectedUserID {
    // pass_token 是给别的用户签的 — 拒绝
}
```

### `Client.IssueServerToken(action string) (*IssueResult, error)`

用默认参数签发一次性 `sct_` server token（无 IP/UID 绑定, 用服务端默认 TTL/maxUses）。

### `Client.IssueServerTokenWithOptions(action string, opts IssueOptions) (*IssueResult, error)`

带完整选项签发 server token。返回的 `Token` 下发给前端, 浏览器作为
`serverToken` prop 传给组件 — 单次消费, 绑定 action, 可选绑定 IP / UID。

```go
issue, err := client.IssueServerTokenWithOptions("login", captchala.IssueOptions{
    BindingIP: userIP,    // 不同 IP 来兑换会被后端拒绝
    TTL:       300,       // 秒
    MaxUses:   5,         // SDK 重试预算
    BindUID:   userID,    // 配合 ValidateResult.UID 校验
})
if err != nil || !issue.OK {
    http.Error(w, issue.Error, http.StatusBadRequest)
    return
}
// 把 issue.Token 下发给浏览器
```

### `IssueResult` / `IssueOptions`

```go
type IssueResult struct {
    OK        bool
    Token     string  // sct_<hex>
    ExpiresIn int     // 秒
    IssuedAt  int64   // unix 秒
    Error     string
    Message   string
}

type IssueOptions struct {
    BindingIP string  // 终端用户 IP, 用于 bind_ip 校验
    TTL       int     // 0 → 服务端默认 (300)
    MaxUses   int     // 0 → 服务端默认
    BindUID   string  // user ID; 校验侧比对 ValidateResult.UID
}
```

### 终端用户身份

如果你的服务器知道用户是谁，可以传入用户 ID、登录名、邮箱、手机号（带国家码）和场景（`login`、`register`、`sms`、`payment`）。频率限制、名单和规则就能按用户生效，而不只是按 IP。字段都是可选的；不要传浏览器或 App 自己上报的值。

```go
issue, err := client.IssueServerTokenWithOptions("login", captchala.IssueOptions{
    BindUID:   user.ID,
    BindEmail: user.Email,
    BindPhone: user.Phone, // +8613800138000
    Scene:     "login",
})

result, err := client.ValidateWith(token, captchala.ValidateOptions{
    ClientIP: ip,
    Identity: captchala.Identity{UID: user.ID, Email: user.Email, Scene: "login"},
})
if err != nil || !result.Valid || result.BindingMismatch() {
    // reject
}
```

不一致不会让 token 失效。如果 token 不能被其他用户使用，请自行拒绝请求。

### 保护关键动作（反欺诈）

在注册、登录、下单或评论时问一次，得到建议：`allow`（放行）、`challenge`（再验证一次）或 `deny`（拒绝）。页面用 `BotSignal.getToken('signup')` 取凭证，只能用一次。应用需要先开启反欺诈。

```go
ip, _, _ := net.SplitHostPort(r.RemoteAddr)
recommendation := captchala.Allow // 没有得到回答时使用；付款类动作可以选 challenge
risk, err := client.Risk(r.FormValue("bot_token"), "signup", captchala.RiskOptions{
	IP:   ip,
	User: captchala.RiskUser{ID: "1042", Email: "jane@example.com"},
})
if err == nil {
	recommendation = risk.Recommendation // allow, challenge or deny
}

// 之后：回报结果，以及删除某个用户的存储内容
if err == nil {
	_ = client.Outcome(risk.EventID, "succeeded")
}
_ = client.EraseUser(captchala.RiskUser{ID: "1042"})
```

- `Client.Risk`：`IP` 是你的服务器看到的访客 IP（建议传）。`Scene`、`Device`、`User` 可选。
- `Client.Outcome` / `Client.UserOutcome`：`succeeded`、`failed`、`confirmed`、`paid`、`refunded`、`chargeback`、`fraud` 或 `legitimate`。回报后，后面的结果会更准。
- `Client.EraseUser`：删除你所有应用中关于此人的全部存储内容，通常几分钟完成。

### `Client.ModerationCheck(input []ModerationItem, userID string) (*ModerationResult, error)`

多模态内容审核。`input` 是 `ModerationItem` 切片 — 文本和 image_url 可以在一次
请求里混合（OpenAI 兼容）。

```go
result, err := client.ModerationCheck([]captchala.ModerationItem{
    captchala.TextItem(userComment),
    captchala.ImageURLItem(uploadedImageURL),
}, userID)

if result.Flagged && result.HasCategory("violence", "csam") {
    // 硬阻断
}
```

### `Client.ModerationText(text, userID string) (*ModerationResult, error)`

纯文本审核快捷方式。

```go
result, err := client.ModerationText("user comment here", userID)
```

### `ModerationItem` / `ModerationResult`

```go
type ModerationItem struct {
    Type     string         // "text" 或 "image_url"
    Text     string         // type="text" 时使用
    ImageURL map[string]any // type="image_url" 时使用 — {"url": "https://..."}
}

// 辅助函数 — 通常优先用而不是手写 item:
captchala.TextItem("...")
captchala.ImageURLItem("https://...")

type ModerationResult struct {
    OK          bool
    Flagged     bool
    Categories  map[string]bool   // category 名 → 是否命中
    ContentType string            // "text" / "image" / "mixed"
    Raw         map[string]any    // 完整上游 payload
    Error       string
    Message     string
}

// 方法:
result.HasCategory("violence", "csam")  // 任一命中即 true
```

## Token 类型

| 前缀 | 来源 | 安全级别 |
|------|------|---------|
| `pt_` | 主服务 | 高 |
| `offline_` | 备用服务 | 中 |
| `dg_` | 主服务降级签发（如额度耗尽） | `Valid` 恒为 `false`，按 `Degraded` 自行决定 |
| `client_` | 纯客户端占位（原生 SDK） | 无 — 见下文 |
| `co_` | 纯客户端占位（Web SDK） | 无 — 见下文 |

### 纯客户端 Token（`client_` / `co_`）

仅当设备**同时**无法连接主服务和备用服务时才会在本地生成，没有签名、服务端无记录。
自 v1.2.3 起 SDK 不再无条件放行：

1. 探测主服务（超时 2 秒），只要有任意 HTTP 响应即说明没有故障 →
   `Valid=false`、`ClientOnly=true`、`Error="client_only_rejected_api_reachable"`。
2. 否则探测备用服务（超时 2 秒），有任意 HTTP 响应同样拒绝（设备本应拿到 `offline_` Token）。
3. 只有两者都不可达（网络错误/超时）时才 `Valid=true`、`ClientOnly=true`、`Offline=true`。

探测结果在进程内缓存：「可达」30 秒，「不可达」5 秒；并发的验证对同一地址只发一次探测，故障期间不会每个请求都等两次超时。

登录、支付等敏感操作可以选择在故障期间也拒绝纯客户端 Token：

```go
client.RejectClientOnly = true
// client_ / co_ → Valid=false，Error=captchala.ErrClientOnlyPolicy（"client_only_rejected_by_policy"）
```

可用 `captchala.IsClientOnlyToken(token)` 判断前缀。

## 完整示例

```go
package main

import (
    "net/http"
    "os"

    "github.com/gin-gonic/gin"
    captchala "github.com/Captcha-La/captchala-go"
)

var captchaClient *captchala.Client

func init() {
    captchaClient = captchala.NewClient(
        os.Getenv("CAPTCHALA_APP_KEY"),
        os.Getenv("CAPTCHALA_APP_SECRET"),
    )
}

// CaptchaMiddleware 验证码验证中间件
func CaptchaMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        token := c.PostForm("captcha_token")
        if token == "" {
            token = c.GetHeader("X-Captcha-Token")
        }

        if token == "" {
            c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
                "error": "missing_captcha_token",
            })
            return
        }

        result, _ := captchaClient.Validate(token)
        if !result.Valid {
            c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
                "error":   "captcha_failed",
                "message": result.Error,
            })
            return
        }

        // 将验证结果传递给后续处理
        c.Set("captcha_offline", result.Offline)
        c.Set("captcha_client_only", result.ClientOnly)

        c.Next()
    }
}

func main() {
    r := gin.Default()

    r.POST("/login", CaptchaMiddleware(), func(c *gin.Context) {
        // 验证码已通过，处理登录逻辑
        c.JSON(http.StatusOK, gin.H{"message": "登录成功"})
    })

    r.Run(":8080")
}
```

## 测试

```bash
# 运行测试
go test -v

# 集成测试（需要真实凭证）
CAPTCHALA_APP_KEY=xxx CAPTCHALA_APP_SECRET=xxx go test -v

# 性能测试
go test -bench=.
```

## License

MIT
