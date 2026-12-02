#include "egl_context.hpp"

#include "drape/gl_functions.hpp"
#include "drape/gl_includes.hpp"

#include "base/assert.hpp"
#include "base/logging.hpp"

#include <EGL/egl.h>
#include <EGL/eglext.h>

#include <cstring>
#include <thread>

#include <unistd.h>

// Named by the Khronos registry; old headers lack some of them.
#ifndef EGL_PLATFORM_SURFACELESS_MESA
#define EGL_PLATFORM_SURFACELESS_MESA 0x31DD
#endif
#ifndef EGL_OPENGL_ES3_BIT
#define EGL_OPENGL_ES3_BIT 0x0040
#endif
#ifndef GL_DEPTH24_STENCIL8
#define GL_DEPTH24_STENCIL8 0x88F0
#endif
#ifndef GL_DEPTH_STENCIL_ATTACHMENT
#define GL_DEPTH_STENCIL_ATTACHMENT 0x821A
#endif
#ifndef EGL_GL_TEXTURE_2D_KHR
#define EGL_GL_TEXTURE_2D_KHR 0x30B1
#endif

namespace d4
{
namespace
{
bool Has(char const * list, char const * name)
{
  if (list == nullptr)
    return false;
  size_t const n = std::strlen(name);
  for (char const * at = std::strstr(list, name); at != nullptr; at = std::strstr(at + n, name))
    if ((at == list || at[-1] == ' ') && (at[n] == ' ' || at[n] == 0))
      return true;
  return false;
}

// EGL_KHR_image_base and EGL_MESA_image_dma_buf_export, by their registry
// signatures: not every EGL header declares the second.
using CreateImageFn = void * (*)(void * display, void * context, unsigned target, void * buffer, EGLint const * attrs);
using DestroyImageFn = unsigned (*)(void * display, void * image);
using ExportQueryFn = unsigned (*)(void * display, void * image, int * fourcc, int * planes, uint64_t * modifiers);
using ExportFn = unsigned (*)(void * display, void * image, int * fds, EGLint * strides, EGLint * offsets);
}  // namespace

EglDisplay::EglDisplay()
{
  // A display that belongs to no window system. Mesa picks the graphics
  // chip's own device for it.
  char const * client = eglQueryString(EGL_NO_DISPLAY, EGL_EXTENSIONS);
  if (Has(client, "EGL_MESA_platform_surfaceless"))
  {
    auto const get =
        reinterpret_cast<PFNEGLGETPLATFORMDISPLAYEXTPROC>(eglGetProcAddress("eglGetPlatformDisplayEXT"));
    if (get != nullptr)
      m_display = get(EGL_PLATFORM_SURFACELESS_MESA, EGL_DEFAULT_DISPLAY, nullptr);
  }
  if (m_display == EGL_NO_DISPLAY)
    m_display = eglGetDisplay(EGL_DEFAULT_DISPLAY);
  EGLint major = 0, minor = 0;
  if (m_display == EGL_NO_DISPLAY || !eglInitialize(m_display, &major, &minor))
  {
    m_display = nullptr;
    m_error = "the graphics driver gave no display without a window";
    return;
  }
  if (!Has(eglQueryString(m_display, EGL_EXTENSIONS), "EGL_KHR_surfaceless_context"))
  {
    m_error = "the graphics driver cannot make a context current without a surface";
    return;
  }
  eglBindAPI(EGL_OPENGL_ES_API);

  // No surface is ever made, but a config is asked for by surface kind, and
  // the default kind is a window, which this display has none of. Asked the
  // way lib/mapcore-gl-probe.py asks, which the phone answered: off-screen
  // buffer configs first, then any.
  EGLint want[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES3_BIT, EGL_RED_SIZE, 8,
                   EGL_GREEN_SIZE,   8,               EGL_BLUE_SIZE,       8,                  EGL_ALPHA_SIZE, 8,
                   EGL_NONE};
  EGLConfig config = nullptr;
  EGLint count = 0;
  if (!eglChooseConfig(m_display, want, &config, 1, &count) || count < 1)
  {
    want[1] = 0;
    if (!eglChooseConfig(m_display, want, &config, 1, &count) || count < 1)
    {
      m_error = "the graphics driver has no OpenGL ES 3 config";
      return;
    }
  }
  m_config = config;
}

EglDisplay::~EglDisplay()
{
  if (m_display != nullptr)
    eglTerminate(m_display);
}

EglContext::EglContext(EglDisplay const & display, EglContext const * shareWith, bool draws, uint32_t width,
                       uint32_t height)
  : m_display(display.Display())
  , m_draws(draws)
  , m_width(width)
  , m_height(height)
{
  eglBindAPI(EGL_OPENGL_ES_API);
  // The engine's Linux shaders say "#version 310 es".
  EGLint const attrs[] = {EGL_CONTEXT_MAJOR_VERSION, 3, EGL_CONTEXT_MINOR_VERSION, 1, EGL_NONE};
  m_context = eglCreateContext(m_display, display.Config(), shareWith != nullptr ? shareWith->m_context : EGL_NO_CONTEXT,
                               attrs);
  if (m_context == EGL_NO_CONTEXT)
  {
    m_context = nullptr;
    LOG(LERROR, ("No OpenGL ES 3.1 context, EGL error", eglGetError()));
  }
}

EglContext::~EglContext()
{
  // The buffer's objects go with the context.
  if (m_context != nullptr)
    eglDestroyContext(m_display, m_context);
  for (int const fd : m_pending.m_fds)
    ::close(fd);
}

void EglContext::MakeCurrent()
{
  eglBindAPI(EGL_OPENGL_ES_API);
  if (!eglMakeCurrent(m_display, EGL_NO_SURFACE, EGL_NO_SURFACE, m_context))
    LOG(LERROR, ("eglMakeCurrent failed, EGL error", eglGetError()));
}

void EglContext::DoneCurrent()
{
  if (m_draws)
    DropTarget();
  eglMakeCurrent(m_display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
}

void EglContext::Resize(uint32_t w, uint32_t h)
{
  // The buffer itself is remade the next time the engine draws to it.
  m_width = w;
  m_height = h;
}

void EglContext::DropTarget()
{
  if (m_fbo != 0)
    ::glDeleteFramebuffers(1, &m_fbo);
  if (m_count != 0)
    ::glDeleteTextures(static_cast<GLsizei>(m_count), m_colors);
  if (m_depth != 0)
    ::glDeleteRenderbuffers(1, &m_depth);
  m_fbo = m_depth = 0;
  m_colors[0] = m_colors[1] = m_colors[2] = 0;
  m_count = m_back = 0;
  m_targetWidth = m_targetHeight = 0;
  if (m_shared)
  {
    // Whoever has these buffers keeps what is in them; nothing new is drawn there.
    m_shared = false;
    m_front.store(kNone);
  }
}

void EglContext::Wake()
{
  if (int const fd = m_wake.load(); fd >= 0)
  {
    uint64_t const one = 1;
    (void)!::write(fd, &one, sizeof(one));
  }
}

void EglContext::Share(bool on, int wakeFd)
{
  m_wake.store(wakeFd);
  if (on)
    m_shareFailed.store(false);  // asked again: tried again
  m_shareWanted.store(on);
}

bool EglContext::TakeShared(Shared & out)
{
  std::lock_guard<std::mutex> lock(m_sharedMutex);
  if (!m_havePending)
    return false;
  out = std::move(m_pending);
  m_pending = Shared{};
  m_havePending = false;
  return true;
}

bool EglContext::Front(uint32_t & generation, uint32_t & index) const
{
  uint64_t const front = m_front.load();
  if (front == kNone)
    return false;
  generation = static_cast<uint32_t>(front >> 32);
  index = static_cast<uint32_t>(front);
  return true;
}

void EglContext::Hold(uint32_t generation, uint32_t index)
{
  m_held.store((static_cast<uint64_t>(generation) << 32) | index);
}

// On the drawing thread, with the buffers made. Every one of them becomes a
// file handle; the set waits for the host to take it.
bool EglContext::Export()
{
  char const * const ext = eglQueryString(m_display, EGL_EXTENSIONS);
  auto const create = reinterpret_cast<CreateImageFn>(eglGetProcAddress("eglCreateImageKHR"));
  auto const destroy = reinterpret_cast<DestroyImageFn>(eglGetProcAddress("eglDestroyImageKHR"));
  auto const query = reinterpret_cast<ExportQueryFn>(eglGetProcAddress("eglExportDMABUFImageQueryMESA"));
  auto const give = reinterpret_cast<ExportFn>(eglGetProcAddress("eglExportDMABUFImageMESA"));
  if (create == nullptr || destroy == nullptr || query == nullptr || give == nullptr ||
      !Has(ext, "EGL_MESA_image_dma_buf_export") || !Has(ext, "EGL_KHR_gl_texture_2D_image"))
  {
    LOG(LERROR, ("The graphics driver gives no buffers away"));
    return false;
  }
  Shared set;
  set.m_width = m_targetWidth;
  set.m_height = m_targetHeight;
  bool whole = true;
  for (uint32_t i = 0; i < m_count && whole; ++i)
  {
    void * const image = create(m_display, m_context, EGL_GL_TEXTURE_2D_KHR,
                                reinterpret_cast<void *>(static_cast<uintptr_t>(m_colors[i])), nullptr);
    if (image == nullptr)
    {
      LOG(LERROR, ("No image of a frame buffer's texture, EGL error", eglGetError()));
      whole = false;
      break;
    }
    int fourcc = 0, planes = 0, fd = -1;
    uint64_t modifier = 0;
    EGLint stride = 0, offset = 0;
    if (!query(m_display, image, &fourcc, &planes, &modifier) || planes != 1 ||
        !give(m_display, image, &fd, &stride, &offset) || fd < 0)
    {
      LOG(LERROR, ("A frame buffer would not be given away, EGL error", eglGetError(), "parts", planes));
      whole = false;
    }
    else
    {
      set.m_fds.push_back(fd);
      if (i == 0)
      {
        set.m_fourcc = static_cast<uint32_t>(fourcc);
        set.m_stride = static_cast<uint32_t>(stride);
        set.m_offset = static_cast<uint32_t>(offset);
        set.m_modifier = modifier;
      }
      else if (set.m_fourcc != static_cast<uint32_t>(fourcc) || set.m_stride != static_cast<uint32_t>(stride) ||
               set.m_offset != static_cast<uint32_t>(offset) || set.m_modifier != modifier)
      {
        LOG(LERROR, ("The frame buffers are not laid out alike"));
        whole = false;
      }
    }
    destroy(m_display, image);
  }
  if (!whole)
  {
    for (int const fd : set.m_fds)
      ::close(fd);
    return false;
  }
  set.m_generation = ++m_generation;
  m_front.store(kNone);  // nothing is finished in this set yet
  {
    std::lock_guard<std::mutex> lock(m_sharedMutex);
    for (int const fd : m_pending.m_fds)
      ::close(fd);  // a set nobody came for
    m_pending = std::move(set);
    m_havePending = true;
  }
  Wake();
  return true;
}

void EglContext::EnsureTarget()
{
  bool const share = m_shareWanted.load() && !m_shareFailed.load();
  if (m_fbo != 0 && m_targetWidth == m_width && m_targetHeight == m_height && share == m_shared)
  {
    if (m_shared && m_shareAgain.exchange(false) && !Export())
    {
      m_shareFailed.store(true);
      Wake();
    }
    return;
  }
  DropTarget();
  if (m_width == 0 || m_height == 0)
    return;

  m_count = share ? kShared : 1;
  ::glGenTextures(static_cast<GLsizei>(m_count), m_colors);
  for (uint32_t i = 0; i < m_count; ++i)
  {
    ::glBindTexture(GL_TEXTURE_2D, m_colors[i]);
    ::glTexStorage2D(GL_TEXTURE_2D, 1, GL_RGBA8, m_width, m_height);
    // One level, so no filter may ask for more: a reader's texture of it is whole.
    ::glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
    ::glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
  }
  ::glBindTexture(GL_TEXTURE_2D, 0);

  ::glGenRenderbuffers(1, &m_depth);
  ::glBindRenderbuffer(GL_RENDERBUFFER, m_depth);
  ::glRenderbufferStorage(GL_RENDERBUFFER, GL_DEPTH24_STENCIL8, m_width, m_height);
  ::glBindRenderbuffer(GL_RENDERBUFFER, 0);

  ::glGenFramebuffers(1, &m_fbo);
  ::glBindFramebuffer(GL_FRAMEBUFFER, m_fbo);
  ::glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, m_colors[0], 0);
  ::glFramebufferRenderbuffer(GL_FRAMEBUFFER, GL_DEPTH_STENCIL_ATTACHMENT, GL_RENDERBUFFER, m_depth);
  if (::glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE)
  {
    LOG(LERROR, ("The", m_width, "x", m_height, "frame buffer is not complete"));
    DropTarget();
    return;
  }
  m_targetWidth = m_width;
  m_targetHeight = m_height;
  m_back = 0;
  if (share)
  {
    m_shareAgain.store(false);
    m_shared = Export();
    if (!m_shared)
    {
      // Drawn into all the same, and read back when a reader asks that way.
      m_shareFailed.store(true);
      Wake();
    }
  }
}

void EglContext::SetFramebuffer(ref_ptr<dp::BaseFramebuffer> framebuffer)
{
  if (framebuffer)
  {
    framebuffer->Bind();
    return;
  }
  // "The screen".
  EnsureTarget();
  ::glBindFramebuffer(GL_FRAMEBUFFER, m_fbo);
}

void EglContext::WantFrame(FrameFn && fn)
{
  std::lock_guard<std::mutex> lock(m_wantMutex);
  m_want = std::move(fn);
}

void EglContext::SetSink(SinkFn && fn)
{
  std::lock_guard<std::mutex> lock(m_wantMutex);
  m_sink = std::move(fn);
}

// What the engine leaves in a frame's alpha is whatever its blending came to
// (measured: under 255 on about half of a map's pixels, as low as 121), which
// is nothing a screen should see through. A reader by memory is handed 255
// instead; a buffer that is given away has it written in, here, with every
// setting this touches put back as the engine had it.
void EglContext::MakeOpaque()
{
  GLboolean const scissor = ::glIsEnabled(GL_SCISSOR_TEST);
  GLfloat was[4] = {0, 0, 0, 0};
  GLboolean mask[4] = {GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE};
  ::glGetFloatv(GL_COLOR_CLEAR_VALUE, was);
  ::glGetBooleanv(GL_COLOR_WRITEMASK, mask);
  if (scissor)
    ::glDisable(GL_SCISSOR_TEST);
  ::glBindFramebuffer(GL_FRAMEBUFFER, m_fbo);
  ::glColorMask(GL_FALSE, GL_FALSE, GL_FALSE, GL_TRUE);
  ::glClearColor(0.0f, 0.0f, 0.0f, 1.0f);
  ::glClear(GL_COLOR_BUFFER_BIT);
  ::glColorMask(mask[0], mask[1], mask[2], mask[3]);
  ::glClearColor(was[0], was[1], was[2], was[3]);
  if (scissor)
    ::glEnable(GL_SCISSOR_TEST);
}

void EglContext::Present()
{
  FrameFn want;
  SinkFn sink;
  {
    std::lock_guard<std::mutex> lock(m_wantMutex);
    want.swap(m_want);
    sink = m_sink;
  }
  if (m_shared && m_fbo != 0)
    MakeOpaque();
  if ((want || sink) && m_fbo != 0)
  {
    size_t const row = static_cast<size_t>(m_targetWidth) * 4;
    m_scratch.resize(row * m_targetHeight);
    ::glBindFramebuffer(GL_FRAMEBUFFER, m_fbo);
    ::glPixelStorei(GL_PACK_ALIGNMENT, 1);
    // Reading waits for the drawing to be done.
    ::glReadPixels(0, 0, m_targetWidth, m_targetHeight, GL_RGBA, GL_UNSIGNED_BYTE, m_scratch.data());
    if (sink)
      sink(m_targetWidth, m_targetHeight, m_scratch.data());
    if (want)
    {
      Frame frame;
      frame.m_width = m_targetWidth;
      frame.m_height = m_targetHeight;
      // OpenGL's first row is the bottom one.
      frame.m_rgba.resize(m_scratch.size());
      for (uint32_t y = 0; y < frame.m_height; ++y)
        std::memcpy(&frame.m_rgba[row * y], &m_scratch[row * (frame.m_height - 1 - y)], row);
      want(std::move(frame));
    }
  }
  else
  {
    // No window to swap: wait for the chip here, so the engine draws no
    // faster than the chip can (as CoMaps' own offscreen Qt context does).
    GLFunctions::glFinish();
  }
  if (m_shared && m_fbo != 0)
  {
    // The chip has finished with this buffer (the read or the wait above),
    // so it is the newest whole frame. The next one goes into a buffer that
    // is neither this nor the one the reader is showing.
    uint32_t const done = m_back;
    m_front.store((static_cast<uint64_t>(m_generation) << 32) | done);
    uint64_t const held = m_held.load();
    for (uint32_t i = 0; i < m_count; ++i)
    {
      if (i == done || (static_cast<uint32_t>(held >> 32) == m_generation && static_cast<uint32_t>(held) == i))
        continue;
      m_back = i;
      break;
    }
    ::glBindFramebuffer(GL_FRAMEBUFFER, m_fbo);
    ::glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, m_colors[m_back], 0);
    Wake();
  }
  ++m_presented;

  // And no faster than it is asked to: nothing else paces a drawing thread
  // that has no display to wait for.
  if (uint32_t const cap = m_capPerSecond.load(); cap > 0)
  {
    auto const period = std::chrono::microseconds(1000000 / cap);
    auto const due = m_lastPresent + period;
    auto const now = std::chrono::steady_clock::now();
    if (due > now)
      std::this_thread::sleep_until(due);
    m_lastPresent = std::chrono::steady_clock::now();
  }
}

EglContextFactory::EglContextFactory(EglDisplay const & display, uint32_t width, uint32_t height)
  : m_display(display)
  , m_width(width)
  , m_height(height)
{}

EglContext * EglContextFactory::Draw()
{
  std::lock_guard<std::mutex> lock(m_contextMutex);
  if (m_draw == nullptr)
    m_draw = std::make_unique<EglContext>(m_display, m_upload.get(), true /* draws */, m_width, m_height);
  return m_draw.get();
}

dp::GraphicsContext * EglContextFactory::GetDrawContext()
{
  return Draw();
}

dp::GraphicsContext * EglContextFactory::GetResourcesUploadContext()
{
  std::lock_guard<std::mutex> lock(m_contextMutex);
  if (m_upload == nullptr)
    m_upload = std::make_unique<EglContext>(m_display, m_draw.get(), false /* draws */, 0, 0);
  return m_upload.get();
}

bool EglContextFactory::IsDrawContextCreated() const
{
  std::lock_guard<std::mutex> lock(m_contextMutex);
  return m_draw != nullptr;
}

bool EglContextFactory::IsUploadContextCreated() const
{
  std::lock_guard<std::mutex> lock(m_contextMutex);
  return m_upload != nullptr;
}

void EglContextFactory::WaitForInitialization(dp::GraphicsContext *)
{
  std::unique_lock<std::mutex> lock(m_initMutex);
  if (m_initialized)
    return;
  if (++m_initCount >= kThreads)
  {
    m_initialized = true;
    m_initCondition.notify_all();
  }
  else
  {
    m_initCondition.wait(lock, [this] { return m_initialized; });
  }
}
}  // namespace d4
