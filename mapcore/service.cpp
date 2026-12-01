#include "service.hpp"

#include "egl_context.hpp"

#include "map/everywhere_search_params.hpp"
#include "map/framework.hpp"
#include "map/gps_tracker.hpp"
#include "map/routing_manager.hpp"
#include "map/routing_mark.hpp"
#include "map/search_api.hpp"

#include "search/result.hpp"

#include "routing/following_info.hpp"
#include "routing/router.hpp"
#include "routing/routing_callbacks.hpp"

#include "drape_frontend/user_event_stream.hpp"

#include "geometry/mercator.hpp"

#include "platform/location.hpp"
#include "platform/platform.hpp"

#include "base/logging.hpp"
#include "base/task_loop.hpp"

#include <atomic>
#include <cerrno>
#include <chrono>
#include <csignal>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <mutex>
#include <optional>
#include <string>
#include <vector>

#include <fcntl.h>
#include <poll.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <unistd.h>

namespace d4
{
namespace
{
using Clock = std::chrono::steady_clock;

double Since(Clock::time_point from)
{
  return std::chrono::duration<double>(Clock::now() - from).count();
}

// The engine's log, cut down to where it spoke. What it says can name a
// place; where in its source it said it cannot.
void QuietLog(base::LogLevel level, base::SrcPoint const & at, std::string const &)
{
  if (level >= base::LWARNING)
    std::fprintf(stderr, "engine %s at %s:%d\n", level >= base::LERROR ? "error" : "warning", at.FileName(), at.Line());
  if (level >= base::g_LogAbortLevel)
    std::abort();
}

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

// The frames both sides map (service.hpp has the layout).
struct Header
{
  uint32_t m_magic;
  uint32_t m_version;
  uint32_t m_width;
  uint32_t m_height;
  std::atomic<uint32_t> m_front;
  uint32_t m_pad;
  std::atomic<uint64_t> m_count;
  uint8_t m_reserved[32];
};
static_assert(sizeof(Header) == 64, "the header is 64 bytes on both sides");
static_assert(std::atomic<uint64_t>::is_always_lock_free && std::atomic<uint32_t>::is_always_lock_free,
              "the counters are read from another process");

class FrameStore
{
public:
  explicit FrameStore(std::string dir) : m_dir(std::move(dir)) {}
  ~FrameStore() { Drop(); }

  // A new file for a new size: a reader of the old one keeps a whole, if
  // stale, picture until it is told of this one.
  bool Resize(uint32_t width, uint32_t height)
  {
    std::lock_guard<std::mutex> lock(m_mutex);
    Drop();
    std::string const path = m_dir + "/mapcore.frame." + std::to_string(++m_generation);
    size_t const size = sizeof(Header) + static_cast<size_t>(width) * height * 4 * 2;
    int const fd = ::open(path.c_str(), O_RDWR | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
    if (fd < 0)
      return false;
    void * mem = MAP_FAILED;
    if (::ftruncate(fd, static_cast<off_t>(size)) == 0)
      mem = ::mmap(nullptr, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    ::close(fd);
    if (mem == MAP_FAILED)
    {
      ::unlink(path.c_str());
      return false;
    }
    m_path = path;
    m_size = size;
    m_header = new (mem) Header{};
    m_header->m_magic = 0x464D3444;  // "D4MF"
    m_header->m_version = 1;
    m_header->m_width = width;
    m_header->m_height = height;
    return true;
  }

  std::string Path()
  {
    std::lock_guard<std::mutex> lock(m_mutex);
    return m_path;
  }

  // On the engine's drawing thread, once a frame.
  void Put(uint32_t width, uint32_t height, uint8_t const * bottomUp)
  {
    std::lock_guard<std::mutex> lock(m_mutex);
    if (m_header == nullptr || width != m_header->m_width || height != m_header->m_height)
      return;  // between sizes
    uint32_t const back = 1 - m_header->m_front.load();
    size_t const row = static_cast<size_t>(width) * 4;
    auto * const dst = reinterpret_cast<uint8_t *>(m_header) + sizeof(Header) + row * height * back;
    for (uint32_t y = 0; y < height; ++y)
    {
      // OpenGL's first row is the bottom one, and the map's own alpha is of
      // no use to a screen.
      auto const * s = reinterpret_cast<uint32_t const *>(bottomUp + row * (height - 1 - y));
      auto * d = reinterpret_cast<uint32_t *>(dst + row * y);
      for (uint32_t x = 0; x < width; ++x)
        d[x] = s[x] | 0xFF000000u;
    }
    m_header->m_front.store(back);
    m_header->m_count.fetch_add(1);
  }

private:
  void Drop()
  {
    if (m_header != nullptr)
      ::munmap(m_header, m_size);
    if (!m_path.empty())
      ::unlink(m_path.c_str());
    m_header = nullptr;
    m_path.clear();
    m_size = 0;
  }

  std::string const m_dir;
  std::mutex m_mutex;
  std::string m_path;
  size_t m_size = 0;
  Header * m_header = nullptr;
  unsigned m_generation = 0;
};

volatile std::sig_atomic_t g_stop = 0;
void OnSignal(int)
{
  g_stop = 1;
}

// The socket: handed over by systemd (which then starts this only when the
// car screen asks), or made here.
int Listen(std::string const & path, bool & ours)
{
  char const * pid = ::getenv("LISTEN_PID");
  char const * fds = ::getenv("LISTEN_FDS");
  ours = false;
  if (pid != nullptr && fds != nullptr && std::atol(pid) == static_cast<long>(::getpid()) && std::atoi(fds) == 1)
    return 3;
  ours = true;
  int const fd = ::socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
  if (fd < 0)
    return -1;
  sockaddr_un addr{};
  addr.sun_family = AF_UNIX;
  if (path.size() >= sizeof(addr.sun_path))
    return -1;
  std::strcpy(addr.sun_path, path.c_str());
  ::unlink(path.c_str());
  if (::bind(fd, reinterpret_cast<sockaddr *>(&addr), sizeof(addr)) != 0 || ::chmod(path.c_str(), 0600) != 0 ||
      ::listen(fd, 2) != 0)
  {
    ::close(fd);
    return -1;
  }
  return fd;
}

void Say(int fd, std::string const & line)
{
  if (fd >= 0)
    (void)::send(fd, line.data(), line.size(), MSG_NOSIGNAL);
}

// A name on its way down the line: one field, one line.
std::string Field(std::string text)
{
  for (char & c : text)
    if (c == '\t' || c == '\n' || c == '\r')
      c = ' ';
  return text;
}

// Why there is no route, in words for a driver.
char const * NoRoute(routing::RouterResultCode code)
{
  using routing::RouterResultCode;
  switch (code)
  {
  case RouterResultCode::NoCurrentPosition: return "Waiting for the car's position";
  case RouterResultCode::StartPointNotFound: return "No road near the car";
  case RouterResultCode::EndPointNotFound: return "No road near that place";
  case RouterResultCode::RouteFileNotExist:
  case RouterResultCode::NeedMoreMaps:
  case RouterResultCode::PointsInDifferentMWM:
  case RouterResultCode::InconsistentMWMandRoute:
  case RouterResultCode::FileTooOld: return "That needs a map file this phone does not have";
  case RouterResultCode::RouteNotFound:
  case RouterResultCode::RouteNotFoundRedressRouteError: return "No way there by road";
  case RouterResultCode::Cancelled: return "Stopped";
  default: return "The route could not be worked out";
  }
}

struct Found
{
  std::string m_name;
  std::string m_address;
  m2::PointD m_at;
};

enum class Trip { Idle, Routing, Preview, Navigating, Arrived };
}  // namespace

int Serve()
{
  base::SetLogMessageFn(&QuietLog);
  std::signal(SIGTERM, OnSignal);
  std::signal(SIGINT, OnSignal);

  char const * runtime = ::getenv("XDG_RUNTIME_DIR");
  if (runtime == nullptr || *runtime != '/')
  {
    std::fprintf(stderr, "FAILED: no XDG_RUNTIME_DIR: there is nowhere private to put the socket\n");
    return 1;
  }
  std::string const dir = std::string(runtime) + "/d4rkside";
  (void)::mkdir(dir.c_str(), 0700);
  bool ours = false;
  int const listener = Listen(dir + "/mapcore.sock", ours);
  if (listener < 0)
  {
    std::fprintf(stderr, "FAILED: could not listen on %s/mapcore.sock\n", dir.c_str());
    return 1;
  }

  Platform & platform = GetPlatform();
  auto owned = std::make_unique<Tasks>();
  Tasks * tasks = owned.get();
  platform.SetGuiThread(std::move(owned));
  platform.SetupMeasurementSystem();

  EglDisplay display;
  if (!display.Error().empty())
  {
    std::fprintf(stderr, "FAILED: %s\n", display.Error().c_str());
    return 1;
  }

  Framework framework{FrameworkParams()};
  framework.SwitchToMapMode(MapMode::Driving);
  std::atomic<int> mode{static_cast<int>(framework.GetMyPositionMode())};
  framework.SetMyPositionModeListener([&mode](location::EMyPositionMode m, bool) { mode = static_cast<int>(m); });

  // Searching and routing. All of it on this thread; the engine's own
  // threads hand their news to it through the task loop.
  std::vector<Found> found;      // what the last search found, in the order sent
  unsigned searchId = 0;         // the app's number for the search being answered
  Trip trip = Trip::Idle;
  std::string tripTold, navTold, limitTold;
  std::string destination;
  bool routeNews = false;
  auto routeCode = routing::RouterResultCode::NoError;
  auto lastNav = Clock::now();
  double fixLat = 0, fixLon = 0, fixCourse = -1;
  bool haveFix = false;
  auto & routes = framework.GetRoutingManager();
  // What the engine would keep on disk of where the car has been or is going,
  // switched off or removed: its track recorder, and the route points it
  // saves so that an app can offer "continue your route" after a restart.
  // (It also saves the view on EnterBackground, which is never called here.)
  // Its settings folder is in memory besides: see the unit file.
  GpsTracker::Instance().SetEnabled(false);
  GpsTracker::Instance().Clear();
  routes.DeleteSavedRoutePoints();
  routes.SetRouteBuildingListener([&, tasks](routing::RouterResultCode code, storage::CountriesSet const &)
  {
    tasks->Push([&routeNews, &routeCode, code]
    {
      routeNews = true;
      routeCode = code;
    });
  });

  FrameStore store(dir);
  std::unique_ptr<EglContextFactory> factory;
  uint32_t width = 0, height = 0;
  bool drawing = false;     // the engine is allowed to draw
  bool wantFollow = true;   // get behind the car when there is a car
  bool courseSeen = false;  // a fix with a course has come since the last try
  int modeTold = -1;
  auto lastStep = Clock::now();
  auto alone = Clock::now();
  std::fprintf(stderr, "listening; the engine is up\n");

  int client = -1;
  std::string pending;
  auto const drop = [&]
  {
    if (client >= 0)
      ::close(client);
    client = -1;
    pending.clear();
    modeTold = -1;
    tripTold.clear();
    navTold.clear();
    limitTold.clear();
    alone = Clock::now();
    // Nobody is looking: stop drawing, keep the engine.
    if (factory != nullptr && drawing)
    {
      framework.SetRenderingDisabled(false /* destroySurface */);
      drawing = false;
    }
  };

  // D4_MAPCORE_TRACE=1: the first word of every line heard and said, for
  // finding out what went on. Never the rest of a line: that is where the
  // positions and the places are.
  bool const trace = ::getenv("D4_MAPCORE_TRACE") != nullptr;
  auto const note = [trace](char const * way, std::string const & line)
  {
    if (trace)
      std::fprintf(stderr, "%s %.*s\n", way, static_cast<int>(std::strcspn(line.c_str(), " \t\n")), line.c_str());
  };

  auto const handle = [&](char const * line)
  {
    note("heard", line);
    unsigned w = 0, h = 0, n = 0, fps = 0;
    int action = 0, index = 0, on = 0;
    double scale = 2.0, lat = 0, lon = 0, acc = 0, kmh = 0, course = 0;
    long long id0 = -1, id1 = -1;
    double x0 = 0, y0 = 0, x1 = 0, y1 = 0;
    char word[16] = {0};
    if (std::strncmp(line, "hello", 5) == 0)
    {
      Say(client, "hello 1\n");
    }
    else if (std::sscanf(line, "size %u %u %lf", &w, &h, &scale) >= 2)
    {
      if (w < 320 || h < 240 || w > 4096 || h > 4096 || scale < 1 || scale > 4)
        return;
      if (factory == nullptr)
      {
        factory = std::make_unique<EglContextFactory>(display, w, h);
        if (!factory->Draw()->IsValid() || !store.Resize(w, h))
        {
          std::fprintf(stderr, "FAILED: no drawing context or no room for the frames\n");
          g_stop = 1;
          return;
        }
        factory->Draw()->SetFrameCap(30);
        factory->Draw()->SetSink([&store](uint32_t fw, uint32_t fh, uint8_t const * px) { store.Put(fw, fh, px); });
        Framework::DrapeCreationParams params;
        params.m_apiVersion = dp::ApiVersion::OpenGLES3;
        params.m_visualScale = static_cast<float>(scale);
        params.m_surfaceWidth = static_cast<int>(w);
        params.m_surfaceHeight = static_cast<int>(h);
        framework.CreateDrapeEngine(make_ref(factory.get()), std::move(params));
        framework.SetRenderingEnabled(nullptr);
        framework.OnSize(static_cast<int>(w), static_cast<int>(h));
        // Tilted while following a route, with the buildings standing up.
        framework.Allow3dMode(true /* allow3d */, true /* allow3dBuildings */);
        drawing = true;
      }
      else if (w != width || h != height)
      {
        if (!store.Resize(w, h))
          return;
        framework.OnSize(static_cast<int>(w), static_cast<int>(h));
      }
      width = w;
      height = h;
      Say(client, "frames " + store.Path() + " " + std::to_string(w) + " " + std::to_string(h) + "\n");
    }
    else if (std::sscanf(line, "fps %u", &fps) == 1)
    {
      if (factory != nullptr && fps >= 1 && fps <= 60)
        factory->Draw()->SetFrameCap(fps);
    }
    else if (std::sscanf(line, "look %15s", word) == 1)
    {
      if (std::strcmp(word, "night") == 0)
        framework.SwitchToMapAppearance(MapAppearance::Dark);
      else if (std::strcmp(word, "day") == 0)
        framework.SwitchToMapAppearance(MapAppearance::Light);
    }
    else if (std::sscanf(line, "fix %lf %lf %lf %lf %lf", &lat, &lon, &acc, &kmh, &course) == 5)
    {
      if (lat < -90 || lat > 90 || lon < -180 || lon > 180)
        return;
      location::GpsInfo info;
      info.m_source = location::EAndroidNative;  // "the device's own receiver"
      info.m_timestamp =
          std::chrono::duration<double>(std::chrono::system_clock::now().time_since_epoch()).count();
      info.m_latitude = lat;
      info.m_longitude = lon;
      info.m_horizontalAccuracy = acc > 0 ? acc : 25.0;
      if (kmh >= 0)
        info.m_speed = kmh / 3.6;
      if (course >= 0)
      {
        info.m_bearing = course;
        courseSeen = true;
      }
      framework.OnLocationUpdate(info);
      haveFix = true;
      fixLat = lat;
      fixLon = lon;
      fixCourse = course;
    }
    else if (std::sscanf(line, "search %u %n", &n, &on) >= 1 && on > 0)
    {
      // A new search takes the place of the one before it.
      searchId = n;
      found.clear();
      std::string const text = line + on;
      framework.GetSearchAPI().CancelAllSearches();
      if (text.empty())
        return;
      search::EverywhereSearchParams params;
      params.m_query = text;
      params.m_inputLocale = "en";
      params.m_onResults = [&, id = n](search::Results results, std::vector<search::ProductInfo>)
      {
        if (id != searchId)
          return;  // an answer to a question no longer asked
        std::optional<m2::PointD> const here = framework.GetCurrentPosition();
        found.clear();
        std::string lines;
        for (auto const & r : results)
        {
          if (r.IsSuggest() || r.GetResultType() != search::Result::Type::Feature)
            continue;
          Found f{r.GetString(), r.GetAddress(), r.GetFeatureCenter()};
          long const metres = here ? static_cast<long>(mercator::DistanceOnEarth(*here, f.m_at)) : -1;
          lines += "r " + std::to_string(id) + "\t" + Field(f.m_name) + "\t" + Field(f.m_address) + "\t" +
                   std::to_string(metres) + "\n";
          found.push_back(std::move(f));
          if (found.size() == 8)
            break;
        }
        lines += "results " + std::to_string(id) + " " + std::to_string(found.size()) + " " +
                 (results.IsEndMarker() ? "1" : "0") + "\n";
        Say(client, lines);
      };
      framework.GetSearchAPI().SearchEverywhere(std::move(params));
    }
    else if (std::sscanf(line, "route %u", &n) == 1)
    {
      // The list may have been replaced by a fuller one since the app drew
      // the one that was touched: the name says which place was meant.
      if (char const * tab = std::strchr(line, '\t'); tab != nullptr)
      {
        std::string const name = tab + 1;
        if (n >= found.size() || Field(found[n].m_name) != name)
        {
          n = static_cast<unsigned>(found.size());
          for (size_t i = 0; i < found.size(); ++i)
            if (Field(found[i].m_name) == name)
            {
              n = static_cast<unsigned>(i);
              break;
            }
        }
      }
      if (n >= found.size())
        return;
      std::optional<m2::PointD> const here = framework.GetCurrentPosition();
      routes.CloseRouting(true /* removeRoutePoints */);
      destination = found[n].m_name;
      if (!here)
      {
        routeNews = true;
        routeCode = routing::RouterResultCode::NoCurrentPosition;
        trip = Trip::Routing;
        return;
      }
      routes.SetRouter(routing::RouterType::Vehicle);
      RouteMarkData start;
      start.m_pointType = RouteMarkType::Start;
      start.m_isMyPosition = true;
      start.m_position = *here;
      routes.AddRoutePoint(std::move(start));
      RouteMarkData finish;
      finish.m_pointType = RouteMarkType::Finish;
      finish.m_title = destination;
      finish.m_position = found[n].m_at;
      routes.AddRoutePoint(std::move(finish));
      routeNews = false;
      trip = Trip::Routing;
      routes.BuildRoute(60 /* timeoutSec */);
    }
    else if (std::strncmp(line, "go", 2) == 0)
    {
      if (trip != Trip::Preview)
        return;
      routes.FollowRoute();
      framework.SwitchToUsingVehicleStyle(true);
      trip = Trip::Navigating;
      wantFollow = false;  // following a route puts the engine behind the car itself
    }
    else if (std::strncmp(line, "end", 3) == 0)
    {
      bool const was = trip == Trip::Navigating || trip == Trip::Arrived;
      routes.CloseRouting(true /* removeRoutePoints */);
      routes.DeleteSavedRoutePoints();
      if (was)
        framework.SwitchToUsingVehicleStyle(false);
      trip = Trip::Idle;
      tripTold.clear();
      wantFollow = true;
      courseSeen = true;
    }
    else if (std::sscanf(line, "t %d %d %u %lld %lf %lf %lld %lf %lf", &action, &index, &n, &id0, &x0, &y0, &id1, &x1,
                         &y1) >= 6)
    {
      if (factory == nullptr || n < 1 || index < 0 || index > 1)
        return;
      df::TouchEvent event;
      switch (action)
      {
      case 0: event.SetTouchType(df::TouchEvent::TOUCH_UP); break;
      case 1: event.SetTouchType(df::TouchEvent::TOUCH_DOWN); break;
      case 2: event.SetTouchType(df::TouchEvent::TOUCH_MOVE); break;
      default: event.SetTouchType(df::TouchEvent::TOUCH_CANCEL); break;
      }
      df::Touch touch;
      touch.m_location = m2::PointF(static_cast<float>(x0), static_cast<float>(y0));
      touch.m_id = id0;
      event.SetFirstTouch(touch);
      touch.m_location = m2::PointF(static_cast<float>(x1), static_cast<float>(y1));
      touch.m_id = n >= 2 ? id1 : -1;
      event.SetSecondTouch(touch);
      // As CoMaps' Android app does: which of the two this event is about.
      event.SetFirstMaskedPointer(static_cast<uint8_t>(n >= 2 ? index : 0));
      framework.TouchEvent(event);
    }
    else if (std::sscanf(line, "zoom %15s", word) == 1)
    {
      if (std::strcmp(word, "in") == 0)
        framework.Scale(Framework::SCALE_MAG, true /* isAnim */);
      else if (std::strcmp(word, "out") == 0)
        framework.Scale(Framework::SCALE_MIN, true /* isAnim */);
    }
    else if (std::strncmp(line, "follow", 6) == 0)
    {
      wantFollow = true;
      courseSeen = true;
    }
    else if (std::sscanf(line, "active %d", &on) == 1)
    {
      if (factory == nullptr)
        return;
      if (on != 0 && !drawing)
      {
        framework.SetRenderingEnabled(nullptr);
        framework.MakeFrameActive();
        drawing = true;
      }
      else if (on == 0 && drawing)
      {
        framework.SetRenderingDisabled(false /* destroySurface */);
        drawing = false;
      }
    }
  };

  while (g_stop == 0)
  {
    tasks->Run();

    // Behind the car, and turning with it once the receiver gives a course.
    // The engine steps one mode at a time and reports where it landed.
    int const m = mode.load();
    if (wantFollow && factory != nullptr && Since(lastStep) > 0.5)
    {
      if (m == location::FollowAndRotate)
        wantFollow = false;
      else if (m == location::NotFollowNoPosition || m == location::NotFollow || (m == location::Follow && courseSeen))
      {
        // Not while it is waiting for a first fix: a step there means "stop waiting".
        courseSeen = false;
        lastStep = Clock::now();
        framework.SwitchMyPositionNextMode();
      }
    }
    if (client >= 0 && m != modeTold)
    {
      modeTold = m;
      Say(client, "mode " + std::to_string(m) + "\n");
      if (trace)
        std::fprintf(stderr, "said mode %d\n", m);
    }

    // The trip: what came of the route that was asked for, and how it goes.
    if (routeNews && trip == Trip::Routing)
    {
      routeNews = false;
      if (routeCode == routing::RouterResultCode::NoError || routeCode == routing::RouterResultCode::HasWarnings)
        trip = Trip::Preview;
      else
      {
        trip = Trip::Idle;
        routes.CloseRouting(true /* removeRoutePoints */);
        tripTold = std::string("trip error\t") + NoRoute(routeCode) + "\n";
        Say(client, tripTold);
      }
    }
    std::string limit = limitTold;  // unchanged until something below knows better
    if (trip != Trip::Idle && Since(lastNav) > 0.4)
    {
      lastNav = Clock::now();
      std::string now;
      routing::FollowingInfo info;
      if (trip != Trip::Routing)
        routes.GetRouteFollowingInfo(info);
      long const left =
          info.IsValid() ? static_cast<long>(info.m_distToTarget.To(platform::Distance::Units::Meters).GetDistance()) : 0;
      switch (trip)
      {
      case Trip::Routing: now = "trip routing\t" + Field(destination) + "\n"; break;
      case Trip::Preview:
        now = "trip preview " + std::to_string(left) + " " + std::to_string(info.m_time) + "\t" + Field(destination) + "\n";
        break;
      case Trip::Navigating:
      case Trip::Arrived:
        if (routes.IsRouteFinished())
          trip = Trip::Arrived;
        now = trip == Trip::Arrived ? "trip arrived\t" + Field(destination) + "\n"
                                    : "trip navigating\t" + Field(destination) + "\n";
        if (trip == Trip::Navigating && info.IsValid())
        {
          long const toTurn = static_cast<long>(info.m_distToTurn.To(platform::Distance::Units::Meters).GetDistance());
          std::string const nav = "nav " + std::to_string(static_cast<int>(info.m_turn)) + " " +
                                  std::to_string(info.m_exitNum) + " " + std::to_string(toTurn) + " " +
                                  std::to_string(left) + " " + std::to_string(info.m_time) + "\t" +
                                  Field(info.m_nextStreetName) + "\n";
          if (nav != navTold)
          {
            navTold = nav;
            Say(client, nav);
          }
          char buf[32];
          std::snprintf(buf, sizeof(buf), "limit %.2f\n", info.m_speedLimitMps >= 0 ? info.m_speedLimitMps * 3.6 : -1.0);
          limit = buf;
        }
        break;
      case Trip::Idle: break;
      }
      if (now != tripTold)
      {
        tripTold = now;
        Say(client, now);
        if (trace)
          std::fprintf(stderr, "said trip %.*s\n", static_cast<int>(std::strcspn(now.c_str() + 5, " \t\n")), now.c_str() + 5);
      }
    }
    else if (trip == Trip::Idle && tripTold != "trip idle\n" && tripTold.rfind("trip error", 0) != 0)
    {
      tripTold = "trip idle\n";
      Say(client, tripTold);
    }
    // The limit on the road the car is on, route or no route.
    if (trip != Trip::Navigating && haveFix && fixCourse >= 0 && Since(lastNav) > 0.4)
    {
      lastNav = Clock::now();
      double const mps = routes.GetRoadSpeedLimitMps(fixLat, fixLon, fixCourse);
      char buf[32];
      std::snprintf(buf, sizeof(buf), "limit %.2f\n", mps >= 0 ? mps * 3.6 : -1.0);
      limit = buf;
      fixCourse = -1;  // asked once a fix, not once a turn of this loop
    }
    if (client >= 0 && !limit.empty() && limit != limitTold)
    {
      limitTold = limit;
      Say(client, limit);
    }

    pollfd fds[2] = {{listener, POLLIN, 0}, {client, POLLIN, 0}};
    int const got = ::poll(fds, client >= 0 ? 2 : 1, 10);
    if (got < 0 && errno != EINTR)
      break;
    if (got > 0 && (fds[0].revents & POLLIN) != 0)
    {
      int const fd = ::accept4(listener, nullptr, nullptr, SOCK_CLOEXEC);
      if (fd >= 0)
      {
        // One car screen: a new caller takes the old one's place.
        drop();
        client = fd;
      }
    }
    else if (got > 0 && client >= 0 && fds[1].revents != 0)
    {
      char buf[4096];
      ssize_t const len = ::recv(client, buf, sizeof(buf), MSG_DONTWAIT);
      if (len <= 0 && !(len < 0 && (errno == EAGAIN || errno == EINTR)))
        drop();
      else if (len > 0)
      {
        pending.append(buf, static_cast<size_t>(len));
        size_t at = 0;
        for (size_t nl = pending.find('\n', at); nl != std::string::npos; nl = pending.find('\n', at))
        {
          pending[nl] = 0;
          handle(pending.c_str() + at);
          at = nl + 1;
        }
        pending.erase(0, at);
        if (pending.size() > 8192)
          drop();  // not a line any app of ours sends
      }
    }
    // Started on demand, gone when not needed: no car screen for half a minute.
    if (client < 0 && Since(alone) > 30.0)
      break;
  }

  drop();
  routes.CloseRouting(true /* removeRoutePoints */);
  routes.DeleteSavedRoutePoints();
  if (factory != nullptr)
  {
    framework.SetRenderingDisabled(true /* destroySurface */);
    framework.DestroyDrapeEngine();
  }
  ::close(listener);
  if (ours)  // systemd's socket stays: the next caller starts us again
    ::unlink((dir + "/mapcore.sock").c_str());
  std::fprintf(stderr, "stopped\n");
  return 0;
}
}  // namespace d4
