cmake_minimum_required(VERSION 3.21)
project(HelloMenu LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

if(NOT CMAKE_SIZEOF_VOID_P EQUAL 8)
    message(FATAL_ERROR "ViceHook plugins must be built as x64.")
endif()

# ViceHook SDK: copy the release zip's SDK/ contents into ./sdk
#   sdk/inc/*.h          (natives.h, main.h, types.h, nativecaller.h)
#   sdk/lib/ViceHook.lib
set(VICEHOOK_SDK "${CMAKE_CURRENT_SOURCE_DIR}/sdk" CACHE PATH "Path to the ViceHook SDK")

if(NOT EXISTS "${VICEHOOK_SDK}/inc/natives.h" OR NOT EXISTS "${VICEHOOK_SDK}/lib/ViceHook.lib")
    message(FATAL_ERROR "ViceHook SDK not found in ${VICEHOOK_SDK}. See sdk/README.txt.")
endif()

add_library(HelloMenu SHARED src/main.cpp)
target_include_directories(HelloMenu PRIVATE "${VICEHOOK_SDK}/inc")
target_link_libraries(HelloMenu PRIVATE "${VICEHOOK_SDK}/lib/ViceHook.lib")
target_compile_definitions(HelloMenu PRIVATE WIN32_LEAN_AND_MEAN NOMINMAX)

# Plugins are DLLs named *.asi
set_target_properties(HelloMenu PROPERTIES PREFIX "" SUFFIX ".asi")

# cmake --install build --config Release  -> copies into the VIctory mods folder
file(TO_CMAKE_PATH "$ENV{LOCALAPPDATA}/victory/mods" VICTORY_MODS_DIR)
install(TARGETS HelloMenu RUNTIME DESTINATION "${VICTORY_MODS_DIR}")
