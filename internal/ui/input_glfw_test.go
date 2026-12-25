// Copyright 2026 The ggfx Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !android && !ios && !js && !nintendosdk && !playstation5

package ui

import "testing"

// TestTouchCallbackFollowsOption checks that the touch callback exists only when the app asks
// for touch events.
func TestTouchCallbackFollowsOption(t *testing.T) {
	if touchCallback(nil, nil, false) != nil {
		t.Error("touchCallback without the option is not nil: the window would report touches")
	}
	if touchCallback(nil, nil, true) == nil {
		t.Error("touchCallback with the option is nil: touches would not be reported")
	}
}
