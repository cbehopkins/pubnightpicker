import { useState } from "react";
import { Accordion } from "react-bootstrap";
import { Navigate, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useRoleStatus } from "../../hooks/useRole";

const locationSection = { path: "/admin/locations", label: "Locations" };
const groupPropertiesSection = { path: "/admin/group-properties", label: "Group properties" };

const adminSections = [
    { path: "/admin/users", label: "Manage Users" },
    { path: "/admin/diagnostics", label: "Diagnostics" },
    { path: "/admin/logs", label: "Logs" },
    { path: "/admin/config", label: "Config" },
];

function AdminLayout() {
    const adminStatus = useRoleStatus("admin");
    const locationStatus = useRoleStatus("canEditLocations");
    const isAdmin = adminStatus.hasPermission;
    const canEditLocations = locationStatus.hasPermission;
    const sections = [
        ...(isAdmin ? [...adminSections, groupPropertiesSection] : []),
        ...(isAdmin || canEditLocations ? [locationSection] : []),
    ];
    const location = useLocation();
    const { pathname } = location;
    const navigate = useNavigate();
    const [collapsedLocationKey, setCollapsedLocationKey] = useState(null);
    const currentSection = sections.find(({ path }) => pathname === path || pathname.startsWith(`${path}/`));

    return (
        <div className="container-fluid px-3 px-md-4 py-4">
            <h1 className="h5 fw-semibold mb-3">Admin</h1>
            {!currentSection && <Outlet />}
            <Accordion
                activeKey={collapsedLocationKey === location.key ? null : currentSection?.path}
                onSelect={(path) => {
                    if (!path) {
                        setCollapsedLocationKey(location.key);
                        return;
                    }
                    setCollapsedLocationKey(null);
                    if (path !== currentSection?.path) {
                        navigate(path);
                    }
                }}
            >
                {sections.map(({ path, label }) => (
                    <Accordion.Item key={path} eventKey={path}>
                        <Accordion.Header>{label}</Accordion.Header>
                        <Accordion.Body>
                            {currentSection?.path === path && <Outlet />}
                        </Accordion.Body>
                    </Accordion.Item>
                ))}
            </Accordion>
        </div>
    );
}

export default function ProtectedAdminLayout() {
    const adminStatus = useRoleStatus("admin");
    const locationStatus = useRoleStatus("canEditLocations");
    if (adminStatus.loading || locationStatus.loading) {
        return <div role="status">Loading permissions...</div>;
    }
    if (!adminStatus.hasPermission && !locationStatus.hasPermission) {
        return <Navigate to="/" replace />;
    }
    return <AdminLayout />;
}
