//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package component

import "testing"

func TestStripRetrievalEcho(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "the echo before a Chinese answer",
			in:   "No results. Write generically.知识库中未检索到相关内容，以下为通用模板。",
			want: "知识库中未检索到相关内容，以下为通用模板。",
		},
		{
			name: "the bare result before a Chinese answer",
			in:   "No results.知识库里没有找到相关制度。",
			want: "知识库里没有找到相关制度。",
		},
		{
			name: "singular, bold, spaced",
			in:   " **No result.** **Write a generic answer.** 制度中没有这一条。",
			want: "制度中没有这一条。",
		},
		{
			name: "an English answer keeps its opening",
			in:   "No results were found for your question.",
			want: "No results were found for your question.",
		},
		{
			name: "an English answer after the echo keeps the echo",
			in:   "No results. Write generically. Here is a general template.",
			want: "No results. Write generically. Here is a general template.",
		},
		{
			name: "nothing to strip",
			in:   "一类地区每人每晚不超过 600 元 [ID:854ad1c4d80e8a96]。",
			want: "一类地区每人每晚不超过 600 元 [ID:854ad1c4d80e8a96]。",
		},
		{
			name: "only the echo",
			in:   "No results.",
			want: "No results.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripRetrievalEcho(tc.in); got != tc.want {
				t.Fatalf("stripRetrievalEcho(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
