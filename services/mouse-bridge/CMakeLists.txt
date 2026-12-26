# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

cmake_minimum_required(VERSION 3.16)
project(aiyolo_mouse_bridge VERSION 0.1.0 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

option(AIYOLO_BUILD_TESTS "Build C++ unit tests" ON)

# 独立进程，绝不链接 RKNN / RGA / V4L2 / MPP 或 Web/Control 依赖。
add_library(aiyolo_mouse_core STATIC
    src/hid_descriptor.cpp
    src/bridge_state.cpp
    src/ep0_router.cpp
    src/linux_udc_probe.cpp
)

target_include_directories(aiyolo_mouse_core PUBLIC include)
target_compile_options(aiyolo_mouse_core PRIVATE -Wall -Wextra -Wpedantic)

add_executable(aiyolo-mouse-bridge src/main.cpp)
target_link_libraries(aiyolo-mouse-bridge PRIVATE aiyolo_mouse_core)
find_package(Threads REQUIRED)
target_link_libraries(aiyolo-mouse-bridge PRIVATE Threads::Threads)

if(AIYOLO_BUILD_TESTS)
    enable_testing()
    add_executable(aiyolo_mouse_bridge_test tests/mouse_bridge_test.cpp)
    target_link_libraries(aiyolo_mouse_bridge_test PRIVATE aiyolo_mouse_core)
    add_test(NAME aiyolo_mouse_bridge_test COMMAND aiyolo_mouse_bridge_test)
endif()

install(TARGETS aiyolo-mouse-bridge RUNTIME DESTINATION bin)
