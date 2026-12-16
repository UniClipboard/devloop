import { useState } from "react";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader } from "@/components/ui/card";
import { OtpInput, type OtpStatus } from "@/components/ui/otp-input";
import { TextField } from "@/components/ui/text-field";
import type { DevLoopDataSource } from "@/datasource";

interface AuthGateProps {
  dataSource: DevLoopDataSource;
  authMode: "cf-access" | "dev-otp";
  orgName: string;
  initialStep: "email" | "otp";
  statusReason?: string;
  statusMessage?: string;
  onAuthenticated: (email: string) => void;
  onToggleTheme: () => void;
  onSwitchToFixture: () => void;
  dark: boolean;
}

export function AuthGate({
  dataSource,
  authMode,
  orgName,
  initialStep,
  statusReason,
  statusMessage,
  onAuthenticated,
  onToggleTheme,
  onSwitchToFixture,
  dark,
}: AuthGateProps) {
  const [step, setStep] = useState<"email" | "otp">(initialStep);
  const [email, setEmail] = useState("operator@example.org");
  const [emailError, setEmailError] = useState("");
  const [sending, setSending] = useState(false);
  const [otp, setOtp] = useState("");
  const [otpStatus, setOtpStatus] = useState<OtpStatus>("idle");
  const [otpError, setOtpError] = useState("");

  const handleSendCode = async (e: React.FormEvent) => {
    e.preventDefault();
    setSending(true);
    setEmailError("");
    try {
      await dataSource.requestOtp(email);
      setOtp("");
      setOtpStatus("idle");
      setOtpError("");
      setStep("otp");
    } catch (err) {
      setEmailError(err instanceof Error ? err.message : "发送验证码失败");
    } finally {
      setSending(false);
    }
  };

  const verifyCode = async (code: string) => {
    setOtpStatus("verifying");
    setOtpError("");
    try {
      const res = await dataSource.verifyOtp(email, code);
      if (res.authenticated) {
        setOtpStatus("success");
        setTimeout(() => onAuthenticated(res.email), 200);
      } else {
        setOtpStatus("error");
        setOtpError("验证未通过");
      }
    } catch (err) {
      setOtpStatus("error");
      setOtpError(err instanceof Error ? err.message : "验证码无效");
    }
  };

  return (
    <div className="dl-auth-wrap" data-testid="auth-screen">
      <div className="dl-auth-top">
        <div className="dl-ws-brand">
          <Avatar name={orgName} kind="agent" shape="square" size={24} />
          <span>DevLoop</span>
          <span className="mono" style={{ color: "var(--ink-3)", fontSize: 11.5, fontWeight: 400 }}>
            {orgName} · {dataSource.kind === "api" ? "Live API" : "Fixture"}
          </span>
        </div>
        <div style={{ display: "flex", gap: 8 }}>
          <Button variant="ghost" size="sm" onClick={onToggleTheme} data-testid="auth-theme-toggle">
            {dark ? "浅色模式" : "深色模式"}
          </Button>
          {dataSource.kind === "api" && (
            <Button
              variant="secondary"
              size="sm"
              onClick={onSwitchToFixture}
              data-testid="auth-switch-fixture"
            >
              切换合成数据源预览
            </Button>
          )}
        </div>
      </div>

      <div className="dl-auth-box">
        <Card>
          <CardHeader
            icon={<Avatar name={orgName} kind="agent" shape="square" size={32} />}
            title={
              authMode === "cf-access"
                ? "需要 Cloudflare Access 认证"
                : step === "email"
                  ? "邮箱验证码登录"
                  : "输入 6 位邮箱验证码"
            }
            description={
              authMode === "cf-access"
                ? "当前服务运行在 Cloudflare Zero Trust Access 保护下，邮箱验证码由 Cloudflare Access 边缘网关直接发送与校验。"
                : step === "email"
                  ? "请输入白名单运维邮箱获取 6 位一次性验证码（本地 / E2E 模式）。"
                  : `已向 ${email} 发送 6 位一次性验证码。`
            }
            action={
              <Badge tone="warning" dot>
                {authMode === "cf-access" ? "CF Access" : "Dev OTP"}
              </Badge>
            }
          />

          <CardContent>
            {authMode === "cf-access" ? (
              <div
                style={{ display: "flex", flexDirection: "column", gap: 12 }}
                data-testid="auth-cf-screen"
              >
                <p
                  style={{ fontSize: 12.5, color: "var(--ink-2)", lineHeight: 1.6 }}
                  data-testid="auth-cf-message"
                >
                  {statusMessage ||
                    "未检测到有效的 Cf-Access-Jwt-Assertion 令牌。请确认 Cloudflare Zero Trust Access 应用已覆盖当前访问域名并刷新页面以触发 Cloudflare 邮箱 PIN 登录。"}
                </p>
                {statusReason === "cf_access_unconfigured" && (
                  <div
                    className="mono"
                    style={{
                      fontSize: 11.5,
                      color: "var(--ink-2)",
                      background: "var(--bg-subtle)",
                      border: "1px solid var(--line)",
                      borderRadius: 6,
                      padding: "8px 10px",
                      lineHeight: 1.6,
                    }}
                  >
                    <div>CF_ACCESS_TEAM_URL=https://&lt;team&gt;.cloudflareaccess.com</div>
                    <div>CF_ACCESS_AUD=&lt;Application Audience Tag&gt;</div>
                    <div>DEVLOOP_UI_ALLOWLIST=you@example.org (可选)</div>
                  </div>
                )}
                <Button
                  variant="primary"
                  size="md"
                  style={{ width: "100%" }}
                  onClick={() => window.location.reload()}
                  data-testid="auth-cf-reload"
                >
                  重新检查 CF Access 会话
                </Button>
              </div>
            ) : step === "email" ? (
              <form
                onSubmit={handleSendCode}
                style={{ display: "flex", flexDirection: "column", gap: 14 }}
                data-testid="auth-email-form"
              >
                <TextField
                  label="运维邮箱"
                  type="email"
                  value={email}
                  onChange={(e) => {
                    setEmail(e.target.value);
                    if (emailError) setEmailError("");
                  }}
                  placeholder="operator@example.org"
                  hint="白名单测试邮箱：operator@example.org"
                  error={emailError || undefined}
                  size="lg"
                  required
                  data-testid="auth-email-input"
                />
                <Button
                  type="submit"
                  variant="primary"
                  size="md"
                  loading={sending}
                  style={{ width: "100%" }}
                  data-testid="auth-send-btn"
                >
                  发送验证码
                </Button>
              </form>
            ) : (
              <div style={{ display: "flex", flexDirection: "column", gap: 16 }} data-testid="auth-otp-form">
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                  <span style={{ fontSize: 12, color: "var(--ink-2)" }}>一次性 PIN 码</span>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setOtp("482910");
                      void verifyCode("482910");
                    }}
                    data-testid="auth-fill-demo-pin"
                  >
                    填入测试码 (482910)
                  </Button>
                </div>

                <div data-testid="auth-otp-wrap">
                  <OtpInput
                    length={6}
                    separator
                    numeric
                    align="center"
                    value={otp}
                    onChange={(val) => {
                      setOtp(val);
                      if (otpStatus === "error") {
                        setOtpStatus("idle");
                        setOtpError("");
                      }
                    }}
                    onComplete={(code) => void verifyCode(code)}
                    status={otpStatus}
                    errorMessage={otpError}
                    successLabel="验证通过"
                    resendIn={58}
                    onResend={() => setOtp("")}
                    label="6 位邮箱验证码"
                  />
                </div>

                <Button
                  variant="primary"
                  size="md"
                  loading={otpStatus === "verifying"}
                  style={{ width: "100%" }}
                  onClick={() => void verifyCode(otp)}
                  data-testid="auth-verify-btn"
                >
                  验证并进入工作台
                </Button>
              </div>
            )}
          </CardContent>

          <CardFooter>
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", width: "100%", fontSize: 11.5, color: "var(--ink-3)" }}>
              {authMode === "dev-otp" && step === "otp" ? (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setStep("email")}
                  data-testid="auth-back-email"
                >
                  ← 更换邮箱
                </Button>
              ) : (
                <span>Reusable Policy · Default-Deny</span>
              )}
              <span className="mono">Cf-Access-Jwt-Assertion</span>
            </div>
          </CardFooter>
        </Card>
      </div>
    </div>
  );
}
