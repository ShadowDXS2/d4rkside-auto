// D4RKSIDE map core: a place for the CoMaps engine to draw with no window.
//
// The engine never opens a window itself. Its host hands it two OpenGL ES
// contexts that share objects, one to draw and one to upload, and "the
// screen" is whatever the draw context binds when the engine asks for the
// default frame buffer. Here that is a buffer of our own, and a finished
// frame can be read back from it: that is how a frame gets to the car.
//
// Checked on the Pixel 7 Pro on 2026-12-01 (D4RKSIDE-Linux's device/cheetah/58-mapcore.sh
// facts): the Mali gives all of this with no window and no display server.
//
// The phone's own screen has too many pixels to read back every frame, so
// for it the frames stay in the graphics chip: the engine draws into three
// buffers in turn, and each is given away once as a file handle that another
// program takes as a texture (Share). Checked on the same phone, through its
// compositor (D4RKSIDE-Linux's device/cheetah/58-maps.sh facts).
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

  // One set of buffers given away: the same size and layout each, as Linux
  // names them (a DRM format, a row's bytes, a layout modifier).
  struct Shared
  {
    uint32_t m_generation = 0;
    uint32_t m_width = 0, m_height = 0;
    uint32_t m_fourcc = 0, m_stride = 0, m_offset = 0;
    uint64_t m_modifier = 0;
    std::vector<int> m_fds;  // whoever takes the set closes these
  };
  // The host's side, from any thread. on: draw into buffers that are given
  // away, from the next frame. wakeFd is an eventfd that is written whenever
  // there is a new set or a new finished frame.
  void Share(bool on, int wakeFd);
  // Give the buffers there are away once more: a new reader of the same ones.
  void ShareAgain() { m_shareAgain.store(true); }
  // The set made since this was last asked, if there is one.
  bool TakeShared(Shared & out);
  // The newest finished frame: which set, and which buffer of it. False
  // until a set has a finished frame.
  bool Front(uint32_t & generation, uint32_t & index) const;
  // The buffer the reader is showing. The engine leaves it alone, and draws
  // into one that is neither that nor the newest.
  void Hold(uint32_t generation, uint32_t index);
  // The driver would not give a buffer away: frames go by memory as before.
  bool ShareFailed() const { return m_shareFailed.load(); }

private:
  void EnsureTarget();
  void DropTarget();
  bool Export();
  void MakeOpaque();
  void Wake();

  void * m_display = nullptr;
  void * m_context = nullptr;
  bool const m_draws;

  // Touched on the drawing thread only.
  uint32_t m_width, m_height;
  uint32_t m_targetWidth = 0, m_targetHeight = 0;
  // Three buffers when they are given away, one when frames are read back.
  static constexpr uint32_t kShared = 3;
  uint32_t m_fbo = 0, m_depth = 0;
  uint32_t m_colors[kShared] = {0, 0, 0};
  uint32_t m_count = 0;       // how many of m_colors there are
  uint32_t m_back = 0;        // the one being drawn into
  bool m_shared = false;      // they have been given away
  uint32_t m_generation = 0;  // of sets given away

  static constexpr uint64_t kNone = ~0ull;
  std::atomic<bool> m_shareWanted{false}, m_shareAgain{false}, m_shareFailed{false};
  std::atomic<int> m_wake{-1};
  std::atomic<uint64_t> m_front{kNone}, m_held{kNone};  // generation << 32 | index
  std::mutex m_sharedMutex;
  Shared m_pending;
  bool m_havePending = false;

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
