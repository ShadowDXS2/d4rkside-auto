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
//   fps N                         frames a second at most (default 30)
//   look day|night
//   fix LAT LON ACC KMH COURSE    KMH and COURSE are -1 when the receiver has none
//   t ACTION INDEX N id x y [id x y]   fingers; ACTION 0 up, 1 down, 2 move, 3 cancel
//   zoom in|out
//   follow                        back behind the car
//   active 0|1                    0 while the app is not on the screen
//   search ID TEXT                places and addresses, nearest the car first
//   route INDEX[<tab>NAME]        a road route from the car to that result; NAME, when
//                                 given, wins if the list has changed under the index
//   go                            follow the route that was found
//   end                           no more route
// And what it is told without asking (<tab> where a name follows):
//   mode N                        0 waiting for a fix, 1 none, 2 not following,
//                                 3 following, 4 following and turning with the car
//   r ID<tab>NAME<tab>ADDRESS<tab>METRES      one result (METRES -1 with no fix)
//   results ID COUNT DONE         the r lines before this are the list; DONE 1 at the end
//   trip idle | routing<tab>NAME | preview METRES SECONDS<tab>NAME
//        | navigating<tab>NAME | arrived<tab>NAME | error<tab>WHY
//   nav TURN EXIT TO_TURN_M LEFT_M LEFT_S<tab>NEXT_STREET   TURN is CoMaps' CarDirection
//   limit KMH                     the road's speed limit; -1 unknown, 0 none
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
