// d4rkside-mapcore: the CoMaps engine drawing a map with no window.
//
// Proof two of three for D4RKSIDE Auto's map (D4RKSIDE-Linux's device/cheetah/58-mapcore.sh):
// start the engine on a buffer of our own, show it a place, wait until the
// map there is drawn, and write the frame to a picture.
//
//   d4rkside-mapcore where LAT LON
//       which map file covers a point (prints its name)
//   d4rkside-mapcore frame OUT.png LAT LON [ZOOM] [light|dark] [WIDTHxHEIGHT] [SCALE]
//       one frame of the map centred there. Defaults: zoom 15, light, 1920x882, scale 2
//   d4rkside-mapcore serve
//       the engine kept running for the car screen (service.hpp)
//
// Where the engine's files are comes from the environment, as in CoMaps:
// MWM_RESOURCES_DIR (styles, symbols, fonts, the world map) and
// MWM_WRITABLE_DIR (map files, in a folder named by their version).
//
// where and frame neither listen nor connect, and the place is the one on
// the command line. serve listens on one socket only the user can reach.
#include "egl_context.hpp"
#include "service.hpp"

#include "map/framework.hpp"

#include "storage/country_info_getter.hpp"

#include "platform/platform.hpp"

#include "geometry/mercator.hpp"

#include "base/logging.hpp"
#include "base/task_loop.hpp"

#include "3party/stb_image/stb_image_write.h"

#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

namespace
{
using Clock = std::chrono::steady_clock;

double Since(Clock::time_point from)
{
  return std::chrono::duration<double>(Clock::now() - from).count();
}

// The engine posts work "to the user interface thread". With no toolkit that
// is this program's own loop.
class Tasks : public base::TaskLoop
{
public:
  PushResult Push(Task && task) override
  {
    std::lock_guard<std::mutex> lock(m_mutex);
    m_tasks.emplace_back(std::move(task));
    return {true, base::TaskLoop::kNoId};
  }

  PushResult Push(Task const & task) override
  {
    std::lock_guard<std::mutex> lock(m_mutex);
    m_tasks.emplace_back(task);
    return {true, base::TaskLoop::kNoId};
  }

  void Run()
  {
    // A task may post another: run them outside the lock.
    std::vector<Task> tasks;
    {
      std::lock_guard<std::mutex> lock(m_mutex);
      tasks.swap(m_tasks);
    }
    for (auto & task : tasks)
      task();
  }

private:
  std::mutex m_mutex;
  std::vector<Task> m_tasks;
};

int Usage()
{
  std::fprintf(stderr, "usage: d4rkside-mapcore where LAT LON\n"
                       "       d4rkside-mapcore frame OUT.png LAT LON [ZOOM] [light|dark] [WIDTHxHEIGHT] [SCALE]\n"
                       "       d4rkside-mapcore serve\n");
  return 2;
}

bool Number(char const * text, double & out)
{
  char * end = nullptr;
  out = std::strtod(text, &end);
  return end != text && *end == 0;
}

int Where(double lat, double lon)
{
  // The engine's stock user-interface thread is Qt's and wants a Qt
  // application; ours needs none.
  GetPlatform().SetGuiThread(std::make_unique<Tasks>());
  Framework framework(FrameworkParams(), false /* loadMaps */);
  auto const id = framework.GetCountryInfoGetter().GetRegionCountryId(mercator::FromLatLon(lat, lon));
  if (id.empty())
  {
    std::fprintf(stderr, "no map file covers that point\n");
    return 1;
  }
  std::printf("%s\n", id.c_str());
  return 0;
}

int FrameTo(std::string const & out, double lat, double lon, int zoom, bool dark, uint32_t width, uint32_t height,
            float scale)
{
  auto const started = Clock::now();
  Platform & platform = GetPlatform();
  auto tasks = std::make_unique<Tasks>();
  Tasks * loop = tasks.get();
  platform.SetGuiThread(std::move(tasks));
  platform.SetupMeasurementSystem();

  d4::EglDisplay display;
  if (!display.Error().empty())
  {
    std::fprintf(stderr, "FAILED: %s\n", display.Error().c_str());
    return 1;
  }

  Framework framework{FrameworkParams()};
  std::printf("engine up, maps registered: %.1f s\n", Since(started));
  auto const centre = mercator::FromLatLon(lat, lon);
  auto const region = framework.GetCountryInfoGetter().GetRegionCountryId(centre);
  std::printf("map file for the point: %s\n", region.empty() ? "none" : region.c_str());

  d4::EglContextFactory factory(display, width, height);
  if (!factory.Draw()->IsValid())
  {
    std::fprintf(stderr, "FAILED: the graphics driver gave no OpenGL ES 3.1 context\n");
    return 1;
  }

  // The engine's own look for driving, light or dark.
  framework.SwitchToMapMode(MapMode::Driving);
  framework.SwitchToMapAppearance(dark ? MapAppearance::Dark : MapAppearance::Light);
  Framework::DrapeCreationParams params;
  params.m_apiVersion = dp::ApiVersion::OpenGLES3;
  params.m_visualScale = scale;
  params.m_surfaceWidth = static_cast<int>(width);
  params.m_surfaceHeight = static_cast<int>(height);
  framework.CreateDrapeEngine(make_ref(&factory), std::move(params));
  framework.SetRenderingEnabled(nullptr);
  framework.OnSize(static_cast<int>(width), static_cast<int>(height));
  framework.SetViewportCenter(centre, zoom, false /* isAnim */);

  // The engine says when everything in view is drawn. Asked the way CoMaps'
  // own screenshot mode asks (qt/screenshoter.cpp): once without redrawing,
  // which waits for the tiles of the place, then once with a redraw. The
  // redraw must not be asked for before the engine has moved to the place:
  // it walks every tile of the view it has, and the view it starts with is
  // the whole world (seen as a drawing thread that never came back).
  enum class Stage { Moving, Tiles, Redraw, Settle, Reading } stage = Stage::Moving;
  std::atomic<bool> ready{false}, have{false};
  d4::Frame frame;
  std::string renderer;
  auto const asked = Clock::now();
  auto settleFrom = asked;
  double readyAfter = 0;
  int rc = 0;
  for (;;)
  {
    loop->Run();
    switch (stage)
    {
    case Stage::Moving:
    {
      auto const at = framework.GetViewportCenter();
      if (factory.Draw()->Presented() > 0 && std::abs(at.x - centre.x) < 1e-4 && std::abs(at.y - centre.y) < 1e-4)
      {
        stage = Stage::Tiles;
        framework.NotifyGraphicsReady([&ready] { ready = true; }, false /* needInvalidate */);
      }
      break;
    }
    case Stage::Tiles:
      if (ready.exchange(false))
      {
        stage = Stage::Redraw;
        framework.NotifyGraphicsReady([&ready] { ready = true; }, true /* needInvalidate */);
      }
      break;
    case Stage::Redraw:
      if (ready.exchange(false))
      {
        readyAfter = Since(asked);
        settleFrom = Clock::now();
        stage = Stage::Settle;
      }
      break;
    case Stage::Settle:
      // Names and signs fade in over the frames after the tiles land.
      framework.MakeFrameActive();
      if (Since(settleFrom) > 0.7)
      {
        stage = Stage::Reading;
        factory.Draw()->WantFrame([&frame, &have, &renderer, &factory](d4::Frame && f)
        {
          // On the drawing thread, where the context is current.
          renderer = factory.Draw()->GetRendererName();
          frame = std::move(f);
          have = true;
        });
      }
      break;
    case Stage::Reading: framework.MakeFrameActive(); break;
    }
    if (have)
      break;
    if (Since(asked) > 60.0)
    {
      char const * const names[] = {"moving to the place", "waiting for its tiles", "waiting for the redraw",
                                    "settling", "reading the frame back"};
      std::fprintf(stderr, "FAILED: no frame within a minute; it stopped at: %s (%llu frames presented)\n",
                   names[static_cast<int>(stage)], static_cast<unsigned long long>(factory.Draw()->Presented()));
      rc = 1;
      break;
    }
    std::this_thread::sleep_for(std::chrono::milliseconds(10));
  }

  uint64_t const frames = factory.Draw()->Presented();
  if (rc != 0)
  {
    // A drawing thread that is stuck would hold an orderly shutdown for ever.
    std::fflush(nullptr);
    std::_Exit(rc);
  }
  // Not EnterBackground: that is where the engine writes the view it was
  // showing into its settings, and the place asked for is not to be kept.
  framework.SetRenderingDisabled(true /* destroySurface */);
  framework.DestroyDrapeEngine();

  // How much of the frame is not the first pixel's colour: a frame of one
  // flat colour is a map that did not draw.
  size_t other = 0;
  size_t const pixels = static_cast<size_t>(frame.m_width) * frame.m_height;
  for (size_t i = 1; i < pixels; ++i)
    if (std::memcmp(&frame.m_rgba[i * 4], &frame.m_rgba[0], 3) != 0)
      ++other;
  // The map's own alpha is of no use in a picture.
  for (size_t i = 0; i < pixels; ++i)
    frame.m_rgba[i * 4 + 3] = 255;
  if (!stbi_write_png(out.c_str(), static_cast<int>(frame.m_width), static_cast<int>(frame.m_height), 4,
                      frame.m_rgba.data(), static_cast<int>(frame.m_width) * 4))
  {
    std::fprintf(stderr, "FAILED: could not write %s\n", out.c_str());
    return 1;
  }
  std::printf("drawn by: %s\n", renderer.c_str());
  std::printf("map ready %.1f s after it was asked for, %llu frames in\n", readyAfter,
              static_cast<unsigned long long>(frames));
  std::printf("frame: %ux%u, %.0f%% of it is not the background colour\n", frame.m_width, frame.m_height,
              pixels > 1 ? 100.0 * static_cast<double>(other) / static_cast<double>(pixels) : 0.0);
  std::printf("wrote %s, %.1f s in all\n", out.c_str(), Since(started));
  return other * 50 < pixels ? 3 : 0;  // under 2% drawn: say so with the exit code
}
}  // namespace

int main(int argc, char * argv[])
{
  // The engine's number parsing wants dots, whatever the locale.
  (void)::setenv("LC_NUMERIC", "C", 1);
  // And it takes the map's language from the environment, and falls over
  // when that names none (a service's bare environment, the "C" locale).
  bool named = false;
  for (char const * var : {"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"})
  {
    char const * v = ::getenv(var);
    if (v != nullptr && *v != 0 && std::strcmp(v, "C") != 0 && std::strcmp(v, "POSIX") != 0 &&
        std::strncmp(v, "C.", 2) != 0)
      named = true;
  }
  if (!named)
    (void)::setenv("LANGUAGE", "en_US", 1);
  if (argc < 2)
    return Usage();
  std::string const verb = argv[1];
  if (verb == "serve")
    return argc == 2 ? d4::Serve() : Usage();
  double lat = 0, lon = 0;
  if (verb == "where")
  {
    if (argc != 4 || !Number(argv[2], lat) || !Number(argv[3], lon))
      return Usage();
    return Where(lat, lon);
  }
  if (verb != "frame" || argc < 5 || !Number(argv[3], lat) || !Number(argv[4], lon))
    return Usage();
  double zoom = 15, scale = 2;
  bool dark = false;
  unsigned width = 1920, height = 882;
  if (argc > 5 && !Number(argv[5], zoom))
    return Usage();
  if (argc > 6)
  {
    if (std::strcmp(argv[6], "dark") == 0)
      dark = true;
    else if (std::strcmp(argv[6], "light") != 0)
      return Usage();
  }
  if (argc > 7 && std::sscanf(argv[7], "%ux%u", &width, &height) != 2)
    return Usage();
  if (argc > 8 && !Number(argv[8], scale))
    return Usage();
  if (lat < -90 || lat > 90 || lon < -180 || lon > 180 || zoom < 1 || zoom > 20 || width < 64 || height < 64 ||
      width > 4096 || height > 4096 || scale < 1 || scale > 4)
    return Usage();
  return FrameTo(argv[2], lat, lon, static_cast<int>(zoom), dark, width, height, static_cast<float>(scale));
}
