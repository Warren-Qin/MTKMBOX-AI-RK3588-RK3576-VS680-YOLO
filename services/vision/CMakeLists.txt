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
project(aiyolo_vision VERSION 0.1.0 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

option(AIYOLO_WITH_RKNN "Enable Rockchip RKNN Runtime NPU inference backend" OFF)
option(AIYOLO_WITH_RGA  "Enable Rockchip librga hardware preprocess backend" OFF)
option(AIYOLO_WITH_MPP  "Enable Rockchip MPP hardware video encoder backend" OFF)
option(AIYOLO_BUILD_TESTS "Build C++ unit tests" ON)
set(AIYOLO_WITH_HDMI_LOOPOUT "AUTO" CACHE STRING "Linux HDMI KMS output (AUTO, ON or OFF)")
set_property(CACHE AIYOLO_WITH_HDMI_LOOPOUT PROPERTY STRINGS AUTO ON OFF)

add_library(aiyolo_vision_core STATIC
    src/coord_mapper.cpp
    src/preprocess.cpp
    src/yolov8_decoder.cpp
    src/tracker.cpp
    src/ipc_server.cpp
    src/v4l2_hdmirx_capture.cpp
    src/hdmi_loopout.cpp
    src/rknn_inference.cpp
    src/inference_pool.cpp
)

find_package(Threads REQUIRED)
target_include_directories(aiyolo_vision_core PUBLIC include)
target_link_libraries(aiyolo_vision_core PUBLIC Threads::Threads)
target_compile_options(aiyolo_vision_core PRIVATE -Wall -Wextra -Wpedantic)

# Only the kernel userspace API headers are used. Existing customer images do
# not need a new libdrm.so, a display server or a privileged helper.
if(NOT AIYOLO_WITH_HDMI_LOOPOUT MATCHES "^(AUTO|ON|OFF)$")
    message(FATAL_ERROR "AIYOLO_WITH_HDMI_LOOPOUT must be AUTO, ON or OFF")
endif()
if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND NOT AIYOLO_WITH_HDMI_LOOPOUT STREQUAL "OFF")
    find_path(DRM_UAPI_DIR drm_mode.h PATH_SUFFIXES libdrm drm)
    if(DRM_UAPI_DIR AND EXISTS "${DRM_UAPI_DIR}/drm.h" AND EXISTS "${DRM_UAPI_DIR}/drm_fourcc.h")
        set(HDMI_KMS_FOUND TRUE)
        target_sources(aiyolo_vision_core PRIVATE src/hdmi_kms.cpp)
        target_include_directories(aiyolo_vision_core SYSTEM PRIVATE ${DRM_UAPI_DIR})
        target_compile_definitions(aiyolo_vision_core PUBLIC AIYOLO_WITH_HDMI_LOOPOUT=1)
    endif()
endif()
if(HDMI_KMS_FOUND)
    message(STATUS "HDMI loop-out: Linux DRM/KMS (${DRM_UAPI_DIR})")
elseif(AIYOLO_WITH_HDMI_LOOPOUT STREQUAL "ON")
    message(FATAL_ERROR "HDMI loop-out requires Linux and DRM UAPI headers (libdrm-dev)")
else()
    message(STATUS "HDMI loop-out: disabled (requires Linux and libdrm-dev headers)")
endif()

if(AIYOLO_WITH_RKNN)
    find_library(RKNNRT_LIB rknnrt)
    if(NOT RKNNRT_LIB)
        message(FATAL_ERROR "AIYOLO_WITH_RKNN=ON but librknnrt was not found")
    endif()
    target_compile_definitions(aiyolo_vision_core PUBLIC AIYOLO_WITH_RKNN=1)
    target_link_libraries(aiyolo_vision_core PUBLIC ${RKNNRT_LIB})
endif()

if(AIYOLO_WITH_RGA)
    find_library(RGA_LIB rga)
    if(NOT RGA_LIB)
        message(FATAL_ERROR "AIYOLO_WITH_RGA=ON but librga was not found")
    endif()
    target_compile_definitions(aiyolo_vision_core PUBLIC AIYOLO_WITH_RGA=1)
    target_link_libraries(aiyolo_vision_core PUBLIC ${RGA_LIB})
endif()

if(AIYOLO_WITH_MPP)
    find_library(MPP_LIB rockchip_mpp)
    if(NOT MPP_LIB)
        message(FATAL_ERROR "AIYOLO_WITH_MPP=ON but librockchip_mpp was not found")
    endif()
    target_compile_definitions(aiyolo_vision_core PUBLIC AIYOLO_WITH_MPP=1)
    target_link_libraries(aiyolo_vision_core PUBLIC ${MPP_LIB})
endif()

find_library(TURBOJPEG_LIB turbojpeg)
find_path(TURBOJPEG_INC turbojpeg.h)
if(TURBOJPEG_LIB AND TURBOJPEG_INC)
    message(STATUS "Found libturbojpeg: ${TURBOJPEG_LIB} (${TURBOJPEG_INC})")
    target_compile_definitions(aiyolo_vision_core PUBLIC AIYOLO_WITH_TURBOJPEG=1)
    target_include_directories(aiyolo_vision_core PUBLIC ${TURBOJPEG_INC})
    target_link_libraries(aiyolo_vision_core PUBLIC ${TURBOJPEG_LIB})
endif()

add_executable(aiyolo-vision src/main.cpp)
target_link_libraries(aiyolo-vision PRIVATE aiyolo_vision_core)

if(AIYOLO_BUILD_TESTS)
    enable_testing()
    function(vision_test name source)
        add_executable(${name} ${source})
        target_link_libraries(${name} PRIVATE aiyolo_vision_core)
        # Existing tests call setup helpers within assert(); Release must
        # exercise the same code as Debug (including starting worker pools).
        if(MSVC)
            target_compile_options(${name} PRIVATE /UNDEBUG)
        else()
            target_compile_options(${name} PRIVATE -UNDEBUG)
        endif()
        add_test(NAME ${name} COMMAND ${name})
        set_tests_properties(${name} PROPERTIES TIMEOUT 30)
    endfunction()
    vision_test(aiyolo_vision_core_test tests/vision_core_test.cpp)
    vision_test(aiyolo_loopout_test tests/hdmi_loopout_test.cpp)
    if(HDMI_KMS_FOUND)
        vision_test(aiyolo_kms_test tests/hdmi_kms_test.cpp)
        target_include_directories(aiyolo_kms_test PRIVATE src ${DRM_UAPI_DIR})
    endif()
endif()

install(TARGETS aiyolo-vision RUNTIME DESTINATION bin)
