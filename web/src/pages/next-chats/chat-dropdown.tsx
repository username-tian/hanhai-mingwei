import {
  ConfirmDeleteDialog,
  ConfirmDeleteDialogNode,
} from '@/components/confirm-delete-dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  ChatDropdownGuard,
  shouldShowChatDropdown,
} from '@/ee/pages/next-chats/chat-dropdown-guard';
import { ResourceSharingDialog } from '@/components/sharing';
import { useDeleteChat } from '@/hooks/use-chat-request';
import { IDialog } from '@/interfaces/database/chat';
import { SharingResourceKind } from '@/interfaces/database/sharing';
import { PenLine, Share2, Trash2 } from 'lucide-react';
import {
  MouseEventHandler,
  PropsWithChildren,
  useCallback,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useRenameChat } from './hooks/use-rename-chat';

export function ChatDropdown({
  chat,
  children,
  showChatRenameModal,
  showPrivilegeModal,
}: PropsWithChildren &
  Pick<ReturnType<typeof useRenameChat>, 'showChatRenameModal'> & {
    chat: IDialog;
    showPrivilegeModal(): void;
  }) {
  const { t } = useTranslation();
  const { deleteChat } = useDeleteChat();
  const [sharingOpen, setSharingOpen] = useState(false);

  const handleOpenSharing: MouseEventHandler<HTMLDivElement> = useCallback(
    (e) => {
      e.stopPropagation();
      setSharingOpen(true);
    },
    [],
  );

  const handleShowChatRenameModal: MouseEventHandler<HTMLDivElement> =
    useCallback(
      (e) => {
        e.stopPropagation();
        showChatRenameModal(chat);
      },
      [chat, showChatRenameModal],
    );

  const handleDelete: MouseEventHandler<HTMLDivElement> = useCallback(() => {
    deleteChat(chat.id);
  }, [chat.id, deleteChat]);

  if (!shouldShowChatDropdown(chat)) {
    return null;
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem
            justifyBetween={false}
            onClick={handleOpenSharing}
            data-testid="chat-share"
          >
            <Share2 /> {t('sharing.share')}
          </DropdownMenuItem>
          <ChatDropdownGuard
            chat={chat}
            showPrivilegeModal={showPrivilegeModal}
            manageItems={
              <DropdownMenuItem
                justifyBetween={false}
                onClick={handleShowChatRenameModal}
              >
                <PenLine /> {t('common.rename')}
              </DropdownMenuItem>
            }
            deleteItems={
              <>
                <DropdownMenuSeparator />
                <ConfirmDeleteDialog
                  onOk={handleDelete}
                  title={t('deleteModal.delChat')}
                  content={{
                    node: (
                      <ConfirmDeleteDialogNode
                        avatar={{ avatar: chat.icon, name: chat.name }}
                        name={chat.name}
                      />
                    ),
                  }}
                >
                  <DropdownMenuItem
                    justifyBetween={false}
                    className="text-state-error"
                    onSelect={(e) => {
                      e.preventDefault();
                    }}
                    onClick={(e) => {
                      e.stopPropagation();
                    }}
                  >
                    <Trash2 /> {t('common.delete')}
                  </DropdownMenuItem>
                </ConfirmDeleteDialog>
              </>
            }
          />
        </DropdownMenuContent>
      </DropdownMenu>
      {sharingOpen && (
        <ResourceSharingDialog
          kind={SharingResourceKind.Chat}
          id={chat.id}
          open={sharingOpen}
          onOpenChange={setSharingOpen}
        />
      )}
    </>
  );
}
