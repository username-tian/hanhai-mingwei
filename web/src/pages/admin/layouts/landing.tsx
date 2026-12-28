import { Routes } from '@/routes';
import { getAdminSessionAuthorization } from '@/utils/authorization-util';
import { Navigate } from 'react-router';

export default function AdminLanding() {
  return (
    <Navigate
      to={getAdminSessionAuthorization() ? Routes.AdminServices : Routes.Login}
      replace
    />
  );
}