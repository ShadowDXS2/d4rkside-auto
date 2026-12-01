// D4RKSIDE map core: a place for the CoMaps engine to draw with no window.
//
// The engine never opens a window itself. Its host hands it two OpenGL ES
// contexts that share objects, one to draw and one to upload, and "the
// screen" is whatever the draw context binds when the engine asks for the
// default frame buffer. Here that is a buffer of our own, and a finished
// frame can be read back from it: that is how a frame gets to the car.
//
// Checked on the Pixel 7 Pro on 2026-12-01 (device/cheetah/58-mapcore.sh
// facts): the Mali gives all of this with no window and no display server.
#pragma once

#include "drape/graphics_context_factory.hpp"
#include "drape/oglcontext.hpp"

#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <functional>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

namespace d4
{
// One drawn frame, top row first, four bytes a pixel (red, green, blue, alpha).
struct Frame
{
  uint32_t m_width = 0;
  uint32_t m_height = 0;
  std::vector<uint8_t> m_rgba;
};

// The connection to the graphics driver. No window, no display server.
class EglDisplay
{
public:
  EglDisplay();
  ~EglDisplay();
  EglDisplay(EglDisplay const &) = delete;
  EglDisplay & operator=(EglDisplay const &) = delete;

  // Empty when everything the engine needs is there; else what was missing.
  std::string const & Error() const { return m_error; }
  void * Display() const { return m_display; }
  void * Config() const { return m_config; }

private:
  void * m_display = nullptr;
  void * m_config = nullptr;
  std::string m_error;
};

class EglContext : public dp::OGLContext
{
public:
  using FrameFn = std::function<void(Frame &&)>;

  // draws: this is the context frames are drawn with (it owns the buffer).
  EglContext(EglDisplay const & display, EglContext const * shareWith, bool draws, uint32_t width, uint32_t height);
  ~EglContext() override;

  bool IsValid() const { return m_context != nullptr; }

  // dp::GraphicsContext, all called by the engine on its own threads.
  void Present() override;
  void MakeCurrent() override;
  void DoneCurrent() override;
  void SetFramebuffer(ref_ptr<dp::BaseFramebuffer> framebuffer) override;
  void Resize(uint32_t w, uint32_t h) override;

  // The host's side, from any thread. The next frame the engine finishes is
  // read back and handed to fn, on the engine's drawing thread.
  void WantFrame(FrameFn && fn);
  // Every finished frame, for as long as a sink is set: its pixels as OpenGL
  // has them (bottom row first), on the drawing thread, valid for the call.
  using SinkFn = std::function<void(uint32_t width, uint32_t height, uint8_t const * bottomUp)>;
  void SetSink(SinkFn && fn);
  // No more than this many frames a second (0: as fast as the chip goes,
  // which on the Pixel 7 Pro was 190 a second and 72 C).
  void SetFrameCap(uint32_t perSecond) { m_capPerSecond.store(perSecond); }
  // Frames finished since the start.
  uint64_t Presented() const { return m_presented.load(); }

private:
  void EnsureTarget();
  void DropTarget();

  void * m_display = nullptr;
  void * m_context = nullptr;
  bool const m_draws;

  // Touched on the drawing thread only.
  uint32_t m_width, m_height;
  uint32_t m_targetWidth = 0, m_targetHeight = 0;
  uint32_t m_fbo = 0, m_color = 0, m_depth = 0;

  std::atomic<uint64_t> m_presented{0};
  std::mutex m_wantMutex;
  FrameFn m_want;
  SinkFn m_sink;
  std::vector<uint8_t> m_scratch;
  std::atomic<uint32_t> m_capPerSecond{0};
  std::chrono::steady_clock::time_point m_lastPresent{};
};

class EglContextFactory : public dp::GraphicsContextFactory
{
public:
  EglContextFactory(EglDisplay const & display, uint32_t width, uint32_t height);

  dp::GraphicsContext * GetDrawContext() override;
  dp::GraphicsContext * GetResourcesUploadContext() override;
  bool IsDrawContextCreated() const override;
  bool IsUploadContextCreated() const override;
  void WaitForInitialization(dp::GraphicsContext * context) override;

  // The drawing context, made on first use if the engine has not asked yet.
  EglContext * Draw();

private:
  // The engine starts a drawing thread and an uploading thread; neither may
  // go on until both have their context (as in CoMaps' own Linux hosts).
  static size_t constexpr kThreads = 2;

  EglDisplay const & m_display;
  uint32_t const m_width, m_height;

  mutable std::mutex m_contextMutex;
  std::unique_ptr<EglContext> m_draw;
  std::unique_ptr<EglContext> m_upload;

  std::mutex m_initMutex;
  std::condition_variable m_initCondition;
  size_t m_initCount = 0;
  bool m_initialized = false;
};
}  // namespace d4
