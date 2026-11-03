import { lazy, Suspense, useEffect } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MotionConfig } from 'motion/react'
import { BrowserRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { Toaster } from 'sonner'
import { UNAUTHORIZED_EVENT } from '@/api/client'
import { AppShell } from '@/components/layout/app-shell'
import { ErrorBoundary } from '@/components/ui/error-boundary'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ThemeProvider, useTheme } from '@/lib/theme'
const ActivityPage = lazy(() => import('@/pages/activity').then((page) => ({ default: page.ActivityPage })))
const DashboardPage = lazy(() => import('@/pages/dashboard').then((page) => ({ default: page.DashboardPage })))
const FilesPage = lazy(() => import('@/pages/files').then((page) => ({ default: page.FilesPage })))
const HostsPage = lazy(() => import('@/pages/hosts').then((page) => ({ default: page.HostsPage })))
const JobsPage = lazy(() => import('@/pages/jobs').then((page) => ({ default: page.JobsPage })))
const KeysPage = lazy(() => import('@/pages/keys').then((page) => ({ default: page.KeysPage })))
const LoginPage = lazy(() => import('@/pages/login').then((page) => ({ default: page.LoginPage })))
const MemoriesPage = lazy(() => import('@/pages/memories').then((page) => ({ default: page.MemoriesPage })))
const MetricsPage = lazy(() => import('@/pages/metrics').then((page) => ({ default: page.MetricsPage })))
const NotFoundPage = lazy(() => import('@/pages/not-found').then((page) => ({ default: page.NotFoundPage })))
const OAuthAuthorizePage = lazy(() =>
  import('@/pages/oauth-authorize').then((page) => ({ default: page.OAuthAuthorizePage })),
)
const TerminalPage = lazy(() => import('@/pages/terminal').then((page) => ({ default: page.TerminalPage })))
const TokensPage = lazy(() => import('@/pages/tokens').then((page) => ({ default: page.TokensPage })))
const SettingsPage = lazy(() => import('@/pages/settings').then((page) => ({ default: page.SettingsPage })))

// 地图页带着世界边界数据（约 100 KB），按需加载，不拖慢其余页面
const MapPage = lazy(() => import('@/pages/map').then((m) => ({ default: m.MapPage })))

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 15_000, retry: 1, refetchOnWindowFocus: false },
  },
})

/** 任何请求拿到 401 都会广播事件，这里统一跳登录并记住来路 */
function AuthGuard() {
  const navigate = useNavigate()
  const location = useLocation()

  useEffect(() => {
    const onUnauthorized = () => {
      if (location.pathname === '/login') return
      // 必须连查询串一起记：OAuth 授权入口的全部参数都在 search 里，丢了就只能让用户从客户端重来
      navigate('/login', {
        replace: true,
        state: { from: location.pathname + location.search },
      })
    }
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
  }, [navigate, location.pathname, location.search])

  return null
}

/** Toaster 需要读主题，因此必须在 ThemeProvider 内部 */
function ThemedToaster() {
  const { resolved } = useTheme()
  // 68 = 顶栏 56px + 12px 间距：窄屏下 toast 默认贴顶会整块盖住顶栏，
  // 汉堡钮与主题菜单在 toast 存续期间既看不见也点不到。
  return (
    <Toaster
      richColors
      position="top-right"
      theme={resolved}
      offset={{ top: 68 }}
      mobileOffset={{ top: 68, left: 16, right: 16 }}
    />
  )
}

export default function App() {
  return (
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <MotionConfig reducedMotion="user">
          <TooltipProvider delayDuration={200}>
            <BrowserRouter>
              <AuthGuard />
              {/* 边界放在 Suspense 外侧：懒加载 chunk 拉取失败时，错误由 Suspense 向外抛出，
                  只有外层边界能同时兜住「加载失败」与「渲染抛错」两种情况 */}
              <ErrorBoundary>
                <Suspense
                  fallback={
                    <div className="grid min-h-[60dvh] place-items-center text-sm text-muted">
                      正在加载页面…
                    </div>
                  }
                >
                  <Routes>
                    <Route path="/login" element={<LoginPage />} />
                    {/* 授权页是给第三方客户端看的独立全页，不套 AppShell 的导航与顶栏 */}
                    <Route path="/oauth/authorize" element={<OAuthAuthorizePage />} />
                    <Route element={<AppShell />}>
                      <Route index element={<DashboardPage />} />
                      <Route
                        path="map"
                        element={
                          <Suspense fallback={<div className="h-[60vh] animate-pulse rounded-[16px] bg-surface-2/60" />}>
                            <MapPage />
                          </Suspense>
                        }
                      />
                      <Route path="hosts" element={<HostsPage />} />
                      <Route path="keys" element={<KeysPage />} />
                      <Route path="tokens" element={<TokensPage />} />
                      <Route path="terminal" element={<TerminalPage />} />
                      <Route path="files" element={<FilesPage />} />
                      <Route path="jobs" element={<JobsPage />} />
                      <Route path="activity" element={<ActivityPage />} />
                      <Route path="metrics" element={<MetricsPage />} />
                      <Route path="memories" element={<MemoriesPage />} />
                      <Route path="settings" element={<SettingsPage />} />
                      {/* 未知路径仍留在 AppShell 内，用户可直接从侧边栏跳走 */}
                      <Route path="*" element={<NotFoundPage />} />
                    </Route>
                  </Routes>
                </Suspense>
              </ErrorBoundary>
            </BrowserRouter>
            <ThemedToaster />
          </TooltipProvider>
        </MotionConfig>
      </QueryClientProvider>
    </ThemeProvider>
  )
}
