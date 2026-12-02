# d4rkside-mapcore, built inside CoMaps' own build: D4RKSIDE-Linux's device/cheetah/58-mapcore.sh
# adds this folder to the end of CoMaps' top CMakeLists.txt, so the engine's
# libraries, include paths and compiler settings are the ones it was built with.
project(d4rkside_mapcore CXX)

add_executable(d4rkside-mapcore
  main.cpp
  egl_context.cpp
  egl_context.hpp
  service.cpp
  service.hpp
)

# Our three files are not bundled into one: an error names the file it is in.
set_target_properties(d4rkside-mapcore PROPERTIES UNITY_BUILD OFF)

target_link_libraries(d4rkside-mapcore
  PRIVATE
    map
    drape_frontend
    drape
    shaders
    storage
    indexer
    platform
    geometry
    base
    stb_image
    EGL
)
