/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { TreeNodeType } from '@/components/ui/async-tree-select';
import { IFile } from '@/interfaces/database/file-manager';
import { uniqBy } from 'lodash';
import { useCallback, useState } from 'react';
import { useFetchPureFileList } from './use-file-request';

/**
 * The folders of the personal file space as a tree that is read a level at a
 * time: the root when the tree is empty, and a folder's own folders when it is
 * opened.
 */
export function useFolderTree() {
  const { fetchList } = useFetchPureFileList();
  const [treeData, setTreeData] = useState<TreeNodeType[]>([]);

  const loadData = useCallback(
    async ({ id }: TreeNodeType) => {
      const ret = await fetchList({ parentId: id as string });
      if (ret.code === 0) {
        setTreeData((tree) => {
          const rootNodes: TreeNodeType[] = id
            ? []
            : [{ id: ret.data.parent_folder.id, parentId: '', title: '/' }];
          return uniqBy(
            tree.concat(
              rootNodes,
              ret.data.files
                .filter((x: IFile) => x.type === 'folder')
                .map((x: IFile) => ({
                  id: x.id,
                  parentId: x.parent_id,
                  title: x.name,
                  isLeaf:
                    typeof x.has_child_folder === 'boolean'
                      ? !x.has_child_folder
                      : false,
                })),
            ),
            'id',
          );
        });
      }
    },
    [fetchList],
  );

  return { treeData, loadData };
}
