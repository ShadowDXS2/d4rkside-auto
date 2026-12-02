// d4rkside-mapcore serve: the engine kept running for the car screen.
//
// One local socket, $XDG_RUNTIME_DIR/d4rkside/mapcore.sock, which only the
// user can reach. The car-screen app (apps/auto/mapview) is its one client:
// it says how big the screen is, where the car is and what the fingers do,
// and reads finished frames from memory both sides map. There is no network
// in it, and nothing it is told is written down: the position lives in the
// engine's memory and nowhere else, and the engine's own log lines are cut
// to "which file, which line" so nothing it might say about a place leaves.
//
// What the app says, one line each:
//   hello 1                       -> hello 1
//   size W H [SCALE]              -> frames PATH W H   (the memory to map)
//   size W H SCALE gpu            frames stay in the graphics chip instead (the
//                                 phone's own screen, too many pixels to copy):
//                                 -> buffers ..., then a frame line for each frame
//   hold GENERATION INDEX         the buffer the app is showing, so the engine
//                                 does not draw into it
//   fps N                         frames a second at most (default 30, 120 at most)
//   look day|night
//   fix LAT LON ACC KMH COURSE    KMH and COURSE are -1 when the receiver has none
//   t ACTION INDEX N id x y [id x y]   fingers; ACTION 0 up, 1 down, 2 move, 3 cancel
//   zoom in|out
//   follow                        back behind the car. A finger that has moved the
//                                 map leaves it where it was put until this is said
//   active 0|1                    0 while the app is not on the screen
//   search ID TEXT                places and addresses, nearest the car first
//   list N                        results in a list at most (8 until said, 40 at most)
//   show INDEX[<tab>NAME]         go to that result on the map and pick it
//   dismiss                       nothing is picked any more
//   view LEFT TOP RIGHT BOTTOM    the part of the window nothing covers, in its
//                                 pixels: a place shown goes in the middle of that
//   by car|foot|bike              how the next route is to be travelled (car until said)
//   route INDEX[<tab>NAME]        a route from the car to that result; NAME, when
//                                 given, wins if the list has changed under the index
//   route                         a route to the place that is picked
//   again                         a route to where the last one went, by the way
//                                 now asked for
//   tilt 0|1                      the view leaning forward along a route and the
//                                 buildings standing up (1 for every new caller)
//   store                         -> store ...: where the map files are
//   regions[<tab>ID]              the regions inside ID, or the countries with no
//                                 ID. With "." for ID: what is on this phone
//   files<tab>ID                  the map files of a region. The engine fetches
//                                 nothing itself: the phone's map app does, checks
//                                 each against the SHA-1 given here, and says maps
//   maps                          map files were put in the folder: take them up
//   delete<tab>ID                 a region's map files off the phone (not along a route)
//   go                            follow the route that was found
//   end                           no more route
//   stop                          the engine exits now; the next caller starts a
//                                 new one (the scale is fixed when it starts)
// And what it is told without asking (<tab> where a name follows):
//   mode N                        0 waiting for a fix, 1 none, 2 not following,
//                                 3 following, 4 following and turning with the car
//   r ID<tab>NAME<tab>ADDRESS<tab>METRES      one result (METRES -1 with no fix)
//   results ID COUNT DONE         the r lines before this are the list; DONE 1 at the end
//   trip idle | routing<tab>NAME | preview METRES SECONDS<tab>NAME
//        | navigating<tab>NAME | arrived<tab>NAME | error<tab>WHY
//   nav TURN EXIT TO_TURN_M LEFT_M LEFT_S<tab>NEXT_STREET   TURN is CoMaps' CarDirection
//   limit KMH                     the road's speed limit; -1 unknown, 0 none
//   place METRES<tab>NAME<tab>KIND<tab>ADDRESS   the place that is picked: a result
//                                 that was shown, or what was under a finger that
//                                 tapped the map (METRES -1 with no fix; any of
//                                 the three may be empty)
//   place none                    nothing is picked
//   store VERSION<tab>FOLDER<tab>SERIES   the folder this engine's map files are in,
//                                 and CoMaps' names for the set of files it reads
//   region FILES HERE BYTES BYTES_HERE<tab>ID<tab>NAME   one region: how many map
//                                 files it is and how big, and how much is here
//   regions COUNT<tab>ID<tab>NAME the region lines before this are what is inside ID.
//                                 For ".", NAME is the country the first is in
//   file BYTES HERE<tab>ID<tab>SHA1   one map file (ID.mwm), HERE 1 when on the phone;
//                                 SHA1 in base64, as CoMaps lists it
//   files COUNT<tab>ID            the file lines before this are that region's
//   maps                          the map files on the phone have changed
//   buffers GENERATION W H FOURCC STRIDE OFFSET MODIFIER COUNT
//                                 COUNT buffers, as file handles sent with this
//                                 line (SCM_RIGHTS): Linux buffers of that DRM
//                                 format and layout, to be taken as textures.
//                                 Rows bottom first, as OpenGL has them, and the
//                                 alpha in them is the map's own, of no use
//   buffers none                  the driver gives no buffers away: ask by memory
//   frame GENERATION INDEX        that buffer of that set holds the newest frame
//   scale SCALE                   after every size: the scale the engine draws at,
//                                 which is the one it was started with
//
// The memory, little-endian, 64 bytes of header then two frames of W*H*4:
//    0 "D4MF"   4 version (1)   8 width   12 height
//   16 front (which of the two frames is whole)   24 count of frames (64 bit)
// Rows top first, four bytes a pixel: red, green, blue, 255.
#pragma once

namespace d4
{
int Serve();
}  // namespace d4
